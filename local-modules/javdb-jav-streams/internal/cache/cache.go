// Package cache 提供带 TTL 的内存缓存和并发请求合并（singleflight 语义）。
//
// 缓存只在模块进程内，配置切换后由调用方用新实例，不跨配置共享。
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

// TTL 缓存：成功和失败可以用不同时长（失败时间更短，避免反复请求被限流）。
type TTL[V any] struct {
	mu       sync.Mutex
	items    map[string]entry[V]
	inflight map[string]*call[V]
	now      func() time.Time
	max      int
}

// New 创建缓存，max 为条目上限，超过时淘汰已过期项，仍超过则整体清空以保证有界。
func New[V any](max int) *TTL[V] {
	if max <= 0 {
		max = 1024
	}
	return &TTL[V]{items: map[string]entry[V]{}, inflight: map[string]*call[V]{}, now: time.Now, max: max}
}

// SetClock 替换时钟，仅供测试使用。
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

// Do 返回缓存值；未命中时执行 fn，同一个 key 的并发调用合并成一次执行。
// ttlFor 根据结果决定缓存时长（成功与失败可不同，返回 0 表示不缓存）。
// 等待方会在自己的 ctx 取消时提前返回，但不会取消正在执行的 fn：
// 它用独立的 ctx 跑完并写入缓存，使后续请求能命中。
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

	// 执行方的 ctx 取消不应让其他等待方一起失败，因此上游调用用脱离取消的 ctx，
	// 但保留 deadline，避免无界等待。
	runCtx := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithDeadline(runCtx, deadline)
		// Cancellation belongs to the shared worker, not its first waiting caller.
		go func() { <-cl.done; cancel() }()
	}
	go func() {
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

// Len 返回当前条目数（含已过期未清理项），供测试使用。
func (c *TTL[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}
