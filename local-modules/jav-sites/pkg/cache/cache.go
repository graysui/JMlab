// Package cache 提供带 TTL 的有界内存缓存和并发请求合并（singleflight 语义）。
package cache

import (
	"context"
	"sync"
	"time"
)

type entry[V any] struct {
	value   V
	err     error
	expires time.Time
}

type call[V any] struct {
	done  chan struct{}
	value V
	err   error
}

// TTL 缓存：支持按结果决定不同 TTL，且首个等待者取消或短超时不中断共享上游任务。
type TTL[V any] struct {
	mu         sync.Mutex
	items      map[string]entry[V]
	inflight   map[string]*call[V]
	now        func() time.Time
	max        int
	jobTimeout time.Duration
}

// New 创建缓存，max 为条目上限。
func New[V any](max int) *TTL[V] {
	if max <= 0 {
		max = 1024
	}
	return &TTL[V]{
		items:      map[string]entry[V]{},
		inflight:   map[string]*call[V]{},
		now:        time.Now,
		max:        max,
		jobTimeout: 30 * time.Second,
	}
}

// SetClock 替换时钟，供测试使用。
func (c *TTL[V]) SetClock(now func() time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// Get 读取未过期的缓存。
func (c *TTL[V]) Get(key string) (V, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || !c.now().Before(e.expires) {
		delete(c.items, key)
		var zero V
		return zero, nil, false
	}
	return e.value, e.err, true
}

// Set 写入缓存。
func (c *TTL[V]) Set(key string, value V, err error, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(key, value, err, ttl)
}

func (c *TTL[V]) setLocked(key string, value V, err error, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	if len(c.items) >= c.max {
		now := c.now()
		for k, e := range c.items {
			if !now.Before(e.expires) {
				delete(c.items, k)
			}
		}
		if len(c.items) >= c.max {
			c.items = map[string]entry[V]{}
		}
	}
	c.items[key] = entry[V]{value: value, err: err, expires: c.now().Add(ttl)}
}

// Do 返回缓存值；未命中时执行 fn，相同 key 的并发调用合并为一次执行。
func (c *TTL[V]) Do(ctx context.Context, key string, fn func(context.Context) (V, error), ttlFor func(V, error) time.Duration) (V, error) {
	c.mu.Lock()
	if e, ok := c.items[key]; ok && c.now().Before(e.expires) {
		c.mu.Unlock()
		return e.value, e.err
	}
	if cl, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		return wait(ctx, cl)
	}
	cl := &call[V]{done: make(chan struct{})}
	c.inflight[key] = cl
	c.mu.Unlock()

	runCtx, cancel := context.WithTimeout(context.Background(), c.jobTimeout)
	go func() {
		defer cancel()
		value, err := fn(runCtx)
		c.mu.Lock()
		cl.value, cl.err = value, err
		if ttl := ttlFor(value, err); ttl > 0 {
			c.setLocked(key, value, err, ttl)
		}
		delete(c.inflight, key)
		c.mu.Unlock()
		close(cl.done)
	}()
	return wait(ctx, cl)
}

func wait[V any](ctx context.Context, cl *call[V]) (V, error) {
	select {
	case <-cl.done:
		return cl.value, cl.err
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}

// Len 返回当前条目数。
func (c *TTL[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}
