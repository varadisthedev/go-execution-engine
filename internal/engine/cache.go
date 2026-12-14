package engine

import (
	"context"
	"errors"
	"sync"
	"time"
)

const cacheCapacity = 64 << 20
const cacheTTL = 15 * time.Minute

type cacheEntry struct {
	result Outcome
	access time.Time
	size   int
}

type compileCall struct {
	done   chan struct{}
	result Outcome
	err    error
}

type artifactCache struct {
	mu      sync.Mutex
	entries map[[32]byte]cacheEntry
	pending map[[32]byte]*compileCall
	bytes   int
}

func (c *artifactCache) get(ctx context.Context, key [32]byte, compile func() (Outcome, error)) (Outcome, bool, error) {
	c.mu.Lock()
	now := time.Now()
	for id, entry := range c.entries {
		if now.Sub(entry.access) >= cacheTTL {
			delete(c.entries, id)
			c.bytes -= entry.size
		}
	}
	if entry, ok := c.entries[key]; ok {
		entry.access = now
		c.entries[key] = entry
		c.mu.Unlock()
		return entry.result, true, nil
	}
	if pending := c.pending[key]; pending != nil {
		c.mu.Unlock()
		select {
		case <-pending.done:
			if (errors.Is(pending.err, context.Canceled) || errors.Is(pending.err, context.DeadlineExceeded)) && ctx.Err() == nil {
				// The original request may have disconnected.
				return c.get(ctx, key, compile)
			}
			return pending.result, true, pending.err
		case <-ctx.Done():
			return Outcome{}, false, ctx.Err()
		}
	}

	call := &compileCall{done: make(chan struct{})}
	c.pending[key] = call
	c.mu.Unlock()
	call.result, call.err = compile()

	c.mu.Lock()
	delete(c.pending, key)
	defer c.mu.Unlock()
	defer close(call.done)
	if call.err == nil && !call.result.Result.TimedOut {
		c.store(key, call.result)
	}
	return call.result, false, call.err
}

func (c *artifactCache) store(key [32]byte, result Outcome) {
	size := 512 + len(result.Result.CompileError)
	for name, data := range result.Files {
		size += len(name) + len(data)
	}
	if size > cacheCapacity {
		return
	}
	for c.bytes+size > cacheCapacity || len(c.entries) >= 512 {
		var oldestKey [32]byte
		var oldest time.Time
		for id, entry := range c.entries {
			if oldest.IsZero() || entry.access.Before(oldest) {
				oldest = entry.access
				oldestKey = id
			}
		}
		c.bytes -= c.entries[oldestKey].size
		delete(c.entries, oldestKey)
	}
	c.entries[key] = cacheEntry{result: result, access: time.Now(), size: size}
	c.bytes += size
}
