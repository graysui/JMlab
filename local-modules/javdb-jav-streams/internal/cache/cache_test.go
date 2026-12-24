package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fixedTTL(d time.Duration) func(int, error) time.Duration {
	return func(int, error) time.Duration { return d }
}

func TestConcurrentCallsMergeIntoOne(t *testing.T) {
	c := New[int](16)
	var calls atomic.Int32
	release := make(chan struct{})
	fn := func(context.Context) (int, error) {
		calls.Add(1)
		<-release
		return 42, nil
	}
	var wg sync.WaitGroup
	results := make([]int, 20)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, err := c.Do(context.Background(), "k", fn, fixedTTL(time.Minute))
			if err != nil {
				t.Error(err)
			}
			results[i] = v
		}(i)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("上游应只调用 1 次，实际 %d 次", n)
	}
	for i, v := range results {
		if v != 42 {
			t.Errorf("results[%d] = %d", i, v)
		}
	}
}

func TestHitDoesNotCallAgain(t *testing.T) {
	c := New[int](16)
	var calls int
	fn := func(context.Context) (int, error) { calls++; return 7, nil }
	for i := 0; i < 3; i++ {
		if v, _ := c.Do(context.Background(), "k", fn, fixedTTL(time.Minute)); v != 7 {
			t.Fatal(v)
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestExpiryTriggersRefetch(t *testing.T) {
	c := New[int](16)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	var calls int
	fn := func(context.Context) (int, error) { calls++; return calls, nil }
	c.Do(context.Background(), "k", fn, fixedTTL(10*time.Minute))
	now = now.Add(9 * time.Minute)
	if v, _ := c.Do(context.Background(), "k", fn, fixedTTL(10*time.Minute)); v != 1 {
		t.Errorf("未过期应命中，得到 %d", v)
	}
	now = now.Add(2 * time.Minute)
	if v, _ := c.Do(context.Background(), "k", fn, fixedTTL(10*time.Minute)); v != 2 {
		t.Errorf("过期后应重取，得到 %d", v)
	}
}

func TestErrorsUseTheirOwnTTL(t *testing.T) {
	c := New[int](16)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	boom := errors.New("boom")
	var calls int
	fn := func(context.Context) (int, error) { calls++; return 0, boom }
	ttl := func(_ int, err error) time.Duration {
		if err != nil {
			return 2 * time.Minute // 失败缓存更短
		}
		return 10 * time.Minute
	}
	c.Do(context.Background(), "k", fn, ttl)
	c.Do(context.Background(), "k", fn, ttl)
	if calls != 1 {
		t.Fatalf("失败期内不应重复请求，calls = %d", calls)
	}
	now = now.Add(3 * time.Minute)
	c.Do(context.Background(), "k", fn, ttl)
	if calls != 2 {
		t.Fatalf("失败缓存过期后应重试，calls = %d", calls)
	}
}

func TestZeroTTLIsNotCached(t *testing.T) {
	c := New[int](16)
	var calls int
	fn := func(context.Context) (int, error) { calls++; return 1, nil }
	c.Do(context.Background(), "k", fn, fixedTTL(0))
	c.Do(context.Background(), "k", fn, fixedTTL(0))
	if calls != 2 {
		t.Fatalf("TTL 为 0 不应缓存，calls = %d", calls)
	}
}

func TestWaiterCancelDoesNotCancelSharedFetch(t *testing.T) {
	c := New[int](16)
	release := make(chan struct{})
	var runs atomic.Int32
	fn := func(ctx context.Context) (int, error) {
		runs.Add(1)
		select {
		case <-release:
			return 9, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, "k", fn, fixedTTL(time.Minute))
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("等待方应收到取消: %v", err)
	}
	// 共享的上游请求不应被取消；结束后结果进入缓存，后续请求命中。
	close(release)
	time.Sleep(50 * time.Millisecond)
	v, err := c.Do(context.Background(), "k", fn, fixedTTL(time.Minute))
	if err != nil || v != 9 {
		t.Fatalf("v=%d err=%v", v, err)
	}
	if runs.Load() != 1 {
		t.Fatalf("上游执行次数 = %d，应为 1", runs.Load())
	}
}

func TestDeadlineIsPropagatedToUpstream(t *testing.T) {
	c := New[int](16)
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Do(ctx, "k", func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	}, fixedTTL(0))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("deadline 没有生效")
	}
}

func TestSizeIsBounded(t *testing.T) {
	c := New[int](8)
	for i := 0; i < 100; i++ {
		c.Set(string(rune('a'+i%26))+string(rune('A'+i/26)), i, nil, time.Hour)
	}
	if c.Len() > 8 {
		t.Fatalf("Len = %d，超过上限 8", c.Len())
	}
}
