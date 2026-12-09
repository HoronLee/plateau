package lro

import (
	"context"
	"fmt"
	"sync"

	goredis "github.com/redis/go-redis/v9"
)

type notifier struct {
	rdb       goredis.UniversalClient
	namespace string

	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func newNotifier(rdb goredis.UniversalClient, namespace string) *notifier {
	return &notifier{
		rdb:       rdb,
		namespace: namespace,
		subs:      make(map[string]map[chan struct{}]struct{}),
	}
}

func (n *notifier) channel(opID string) string {
	return fmt.Sprintf("plateau:lro:%s:op:%s", n.namespace, opID)
}

func (n *notifier) Publish(ctx context.Context, opID string) {
	if n.rdb != nil {
		_ = n.rdb.Publish(ctx, n.channel(opID), "1").Err()
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.subs[opID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Subscribe registers a notification listener for opID BEFORE callers inspect
// current database state (Subscribe-before-Check). When backed by Redis, it
// awaits the SUBSCRIBE confirmation frame before returning.
func (n *notifier) Subscribe(ctx context.Context, opID string) (<-chan struct{}, func(), error) {
	if n.rdb != nil {
		pubsub := n.rdb.Subscribe(ctx, n.channel(opID))
		if _, err := pubsub.Receive(ctx); err != nil {
			_ = pubsub.Close()
			return nil, nil, fmt.Errorf("lro: subscribe operation %q: %w", opID, err)
		}
		out := make(chan struct{}, 1)
		msgCh := pubsub.Channel()
		done := make(chan struct{})
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				close(done)
				_ = pubsub.Close()
			})
		}
		go func() {
			for {
				select {
				case <-done:
					return
				case _, ok := <-msgCh:
					if !ok {
						return
					}
					select {
					case out <- struct{}{}:
					default:
					}
				}
			}
		}()
		return out, cleanup, nil
	}

	ch := make(chan struct{}, 1)
	n.mu.Lock()
	set := n.subs[opID]
	if set == nil {
		set = make(map[chan struct{}]struct{})
		n.subs[opID] = set
	}
	set[ch] = struct{}{}
	n.mu.Unlock()

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			n.mu.Lock()
			if current := n.subs[opID]; current != nil {
				delete(current, ch)
				if len(current) == 0 {
					delete(n.subs, opID)
				}
			}
			n.mu.Unlock()
		})
	}
	return ch, cleanup, nil
}
