package redis

import (
	"context"
	"testing"
	"time"

	"github.com/Servora-Kit/plateau/infra/cache"
	"github.com/stretchr/testify/require"
)

func TestSupportCachesEmptyRedisValue(t *testing.T) {
	client := newTestClient(t)
	ctx := t.Context()
	key := "test:cache:" + t.Name()
	require.NoError(t, client.Del(ctx, key).Err())
	defer client.Del(context.Background(), key)
	support := cache.NewSupport(NewStore(client), cache.Options{CacheEmpty: true, NegativeTTL: time.Minute})
	loads := 0
	lookup := func() {
		got, err := support.GetOrLoad(ctx, key, time.Hour, func(context.Context) ([]byte, error) {
			loads++
			return nil, nil
		})
		require.NoError(t, err)
		require.Nil(t, got)
	}
	lookup()
	lookup()
	require.Equal(t, 1, loads)
	ttl, err := client.PTTL(ctx, key).Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.LessOrEqual(t, ttl, time.Minute)
	require.NoError(t, client.PExpireAt(ctx, key, time.Unix(1, 0)).Err())
	lookup()
	require.Equal(t, 2, loads)
}
