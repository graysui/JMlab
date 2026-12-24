package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTLSingleflightAndCallerCancel(t *testing.T) {
	c := New[string](16)
	var runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	fn := func(ctx context.Context) (string, error) {
		if runs.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return "ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	// 首个调用者极短超时取消，但后台任务应继续完成并写入缓存
	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := c.Do(shortCtx, "k1", fn, func(string, error) time.Duration { return time.Minute })
	if err == nil {
		t.Fatal("首个短超时调用者应返回超时")
	}
	<-started

	var wg sync.WaitGroup
	var got2 string
	var err2 error
	wg.Add(1)
	go func() {
		defer wg.Done()
		got2, err2 = c.Do(context.Background(), "k1", fn, func(string, error) time.Duration { return time.Minute })
	}()
	close(release)
	wg.Wait()

	if err2 != nil || got2 != "ok" {
		t.Fatalf("合并等待者应拿到结果: got=%q err=%v", got2, err2)
	}
	if runs.Load() != 1 {
		t.Fatalf("并发请求应合并为 1 次上游执行, got %d", runs.Load())
	}
}
