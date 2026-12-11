package api

import (
	"container/list"
	"context"
	"errors"
	"sync"
)

var errBusy = errors.New("Server busy, try again shortly")

type queueStats struct {
	Active        int   `json:"active"`
	Queued        int   `json:"queued"`
	MaxConcurrent int   `json:"maxConcurrent"`
	MaxQueue      int   `json:"maxQueue"`
	Rejected      uint64 `json:"rejected"`
}

type queue struct {
	mu            sync.Mutex
	stats         queueStats
	waiting       list.List
}

type waiter struct {
	ctx   context.Context
	ready chan struct{}
	entry *list.Element
}

func (q *queue) snapshot() queueStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats
}

func (q *queue) acquire(ctx context.Context) error {
	q.mu.Lock()
	if err := ctx.Err(); err != nil {
		q.mu.Unlock()
		return err
	}
	if q.stats.Active < q.stats.MaxConcurrent {
		q.stats.Active++
		q.mu.Unlock()
		return nil
	}
	if q.stats.Queued >= q.stats.MaxQueue {
		q.stats.Rejected++
		q.mu.Unlock()
		return errBusy
	}
	w := &waiter{ctx: ctx, ready: make(chan struct{})}
	w.entry = q.waiting.PushBack(w)
	q.stats.Queued++
	q.mu.Unlock()

	select {
	case <-w.ready:
		if err := ctx.Err(); err != nil {
			q.release()
			return err
		}
		return nil
	case <-ctx.Done():
		q.mu.Lock()
		if w.entry != nil {
			q.remove(w)
		} else {
			select {
			case <-w.ready:
				q.releaseLocked()
			default:
				// releaseLocked already removed this cancelled waiter.
			}
		}
		q.mu.Unlock()
		return ctx.Err()
	}
}

func (q *queue) remove(w *waiter) {
	q.waiting.Remove(w.entry)
	w.entry = nil
	q.stats.Queued--
}

func (q *queue) release() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.releaseLocked()
}

func (q *queue) releaseLocked() {
	for entry := q.waiting.Front(); entry != nil; entry = q.waiting.Front() {
		w := entry.Value.(*waiter)
		q.remove(w)
		if w.ctx.Err() == nil {
			close(w.ready)
			return
		}
	}
	q.stats.Active--
}
