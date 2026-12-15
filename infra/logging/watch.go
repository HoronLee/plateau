package logging

import (
	"context"
	"fmt"
	"slices"
	"time"
)

const (
	watchBatchSize   = 256
	rescanWindow     = 30 * time.Second
	dedupWindowLimit = 4096
)

// Watch sends an initial tail across the authorized workload scope, then scans forward
// in batches. Each poll overlaps the previous one to pick up late collector flushes.
// Callbacks run serially, outside database cursors.
func (r *Reader) Watch(ctx context.Context, resolve ScopeResolver, req WatchRequest, send func(Record) error) error {
	if resolve == nil || send == nil {
		return fmt.Errorf("%w: missing watch callback", ErrInvalidArgument)
	}
	if req.TailLines < 0 || req.TailLines > 2000 {
		return fmt.Errorf("%w: invalid tail size", ErrInvalidArgument)
	}
	if req.TailLines == 0 {
		req.TailLines = 100
	}
	now := time.Now().UTC()
	if req.Since != 0 {
		if !req.Filter.Start.IsZero() || req.Since < time.Second || req.Since > 24*time.Hour {
			return fmt.Errorf("%w: invalid relative start", ErrInvalidArgument)
		}
		req.Filter.Start = now.Add(-req.Since)
	}
	if err := req.Filter.validate(); err != nil {
		return err
	}
	w := subscription{resolve: resolve, send: send}
	if err := w.poll(ctx, r, req.Filter, req.TailLines); err != nil || !req.Follow {
		return err
	}

	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		// Overlap the previous poll, including the time spent draining it. For a
		// fixed interval rescan its trailing window while data is still retained.
		filter := req.Filter
		if !filter.End.IsZero() && filter.End.Before(now) {
			now = filter.End
		}
		if start := now.Add(-rescanWindow); start.After(filter.Start) {
			filter.Start = start
		}
		now = time.Now().UTC()
		// Freeze each poll so continuous output cannot starve the next rescan.
		if filter.End.IsZero() || filter.End.After(now) {
			filter.End = now
		}
		if !filter.End.After(now.Add(-r.retention)) {
			return nil
		}
		if err := w.poll(ctx, r, filter, 0); err != nil {
			return err
		}
	}
}

type subscription struct {
	resolve ScopeResolver
	send    func(Record) error
	seen    dedupWindow
}

func (w *subscription) poll(ctx context.Context, r *Reader, filter Filter, tail int) error {
	outputKey := w.seen.floor
	for readOutput := true; readOutput; {
		if err := ctx.Err(); err != nil {
			return err
		}
		scope, err := w.resolve(ctx)
		if err != nil {
			return err
		}
		// A future start may be beyond this poll's temporary upper bound.
		if !filter.End.IsZero() && !filter.Start.Before(filter.End) {
			return nil
		}
		q, err := r.query(scope.Targets, filter)
		if err != nil || q.where == "" {
			return err
		}
		limit := watchBatchSize
		if tail > 0 {
			limit = tail + 1
		}
		records, err := r.records(ctx, q, outputKey, limit, tail > 0)
		if err != nil {
			return err
		}
		if tail > 0 {
			// Keep excluded history out of the next rescan.
			if len(records) > tail {
				w.seen.floor = cursor{records[tail].Time, records[tail].ID}
				records = records[:tail]
			}
			slices.Reverse(records)
		}
		readOutput = tail == 0 && len(records) == limit
		for _, rec := range records {
			outputKey = cursor{rec.Time, rec.ID}
			if err := deliver(ctx, &w.seen, outputKey, rec, w.send); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func deliver(ctx context.Context, s *dedupWindow, key cursor, value Record, send func(Record) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := s.ids[key.ID]; ok {
		return nil
	}
	if err := send(value); err != nil {
		return err
	}
	s.add(key)
	return nil
}

// dedupWindow bounds memory used by overlapping poll deduplication. When a burst
// exceeds the UID ring, advance the rescan floor as keys are evicted.
type dedupWindow struct {
	ids   map[string]struct{}
	keys  []cursor
	index int
	floor cursor
}

func (s *dedupWindow) add(key cursor) {
	if s.ids == nil {
		s.ids = make(map[string]struct{})
	}
	s.ids[key.ID] = struct{}{}
	if len(s.keys) < dedupWindowLimit {
		s.keys = append(s.keys, key)
		return
	}
	old := s.keys[s.index]
	delete(s.ids, old.ID)
	if old.Time.After(s.floor.Time) || (old.Time.Equal(s.floor.Time) && old.ID > s.floor.ID) {
		s.floor = old
	}
	s.keys[s.index] = key
	s.index = (s.index + 1) % dedupWindowLimit
}
