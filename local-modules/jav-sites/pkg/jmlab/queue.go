package jmlab

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrQueueFull 表示有界后台队列已满。
var ErrQueueFull = errors.New("后台任务队列已满")

// JobQueue 是按 key 去重、有界并发、独立生命周期的后台任务队列。
// 调用方 RPC 的短预算到期不会取消队列内正在执行的共享任务；
// 但队列 Close()（如配置切换淘汰或进程关闭）会立即取消剩余任务。
type JobQueue[V any] struct {
	maxPending int
	maxWorkers int
	jobTimeout time.Duration

	mu      sync.Mutex
	closed  bool
	jobs    map[string]*job[V]
	pending []*job[V]
	workers int
	runCtx  context.Context
	cancel  context.CancelFunc
}

type job[V any] struct {
	key  string
	fn   func(context.Context) (V, error)
	done chan struct{}
	val  V
	err  error
}

// NewJobQueue 创建有界后台队列。
func NewJobQueue[V any](maxPending, maxWorkers int, jobTimeout time.Duration) *JobQueue[V] {
	if maxPending <= 0 {
		maxPending = 512
	}
	if maxWorkers <= 0 {
		maxWorkers = 2
	}
	if jobTimeout <= 0 {
		jobTimeout = 30 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &JobQueue[V]{
		maxPending: maxPending,
		maxWorkers: maxWorkers,
		jobTimeout: jobTimeout,
		jobs:       map[string]*job[V]{},
		runCtx:     ctx,
		cancel:     cancel,
	}
}

// Close 停止接受新任务并取消所有进行中的后台任务。
func (q *JobQueue[V]) Close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	q.cancel()
	for _, j := range q.pending {
		j.err = context.Canceled
		delete(q.jobs, j.key)
		close(j.done)
	}
	q.pending = nil
	q.mu.Unlock()
}

// Submit 提交或复用同 key 的后台任务，并最多等待 waitCtx 结束。
// 若任务在 waitCtx 结束前完成，返回 completed=true 与结果；
// 若 waitCtx 超时/取消，任务仍在后台继续运行，返回 completed=false, pending=true。
func (q *JobQueue[V]) Submit(waitCtx context.Context, key string, fn func(context.Context) (V, error)) (val V, err error, completed bool, pending bool) {
	j, ok := q.enqueue(key, fn)
	if !ok {
		return val, ErrQueueFull, false, true
	}
	select {
	case <-j.done:
		return j.val, j.err, true, false
	case <-waitCtx.Done():
		return val, waitCtx.Err(), false, true
	}
}

// InFlight 判断指定 key 是否有后台任务排队或执行中。
func (q *JobQueue[V]) InFlight(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.jobs[key]
	return ok
}

func (q *JobQueue[V]) enqueue(key string, fn func(context.Context) (V, error)) (*job[V], bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil, false
	}
	if existing, ok := q.jobs[key]; ok {
		return existing, true
	}
	if len(q.jobs) >= q.maxPending {
		return nil, false
	}
	j := &job[V]{key: key, fn: fn, done: make(chan struct{})}
	q.jobs[key] = j
	q.pending = append(q.pending, j)
	if q.workers < q.maxWorkers {
		q.workers++
		go q.worker()
	}
	return j, true
}

func (q *JobQueue[V]) worker() {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 || q.closed {
			q.workers--
			q.mu.Unlock()
			return
		}
		j := q.pending[0]
		q.pending = q.pending[1:]
		q.mu.Unlock()

		ctx, cancel := context.WithTimeout(q.runCtx, q.jobTimeout)
		val, err := j.fn(ctx)
		cancel()

		q.mu.Lock()
		j.val, j.err = val, err
		delete(q.jobs, j.key)
		close(j.done)
		q.mu.Unlock()
	}
}
