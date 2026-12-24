package httpx

import (
	"context"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testClient func(context.Context, string, string, map[string]string, io.Reader) (*Response, error)

func (f testClient) Do(c context.Context, m, u string, h map[string]string, b io.Reader) (*Response, error) {
	return f(c, m, u, h, b)
}
func TestGovernorSerializesAndSpacesAcrossWrappers(t *testing.T) {
	var running, peak atomic.Int32
	var mu sync.Mutex
	var starts []time.Time
	base := testClient(func(context.Context, string, string, map[string]string, io.Reader) (*Response, error) {
		n := running.Add(1)
		if n > peak.Load() {
			peak.Store(n)
		}
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		running.Add(-1)
		return &Response{Status: 200}, nil
	})
	g := NewGovernor(nil)
	g.Interval = 30 * time.Millisecond
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = g.Wrap("site", base).Do(context.Background(), "GET", "https://a.test", nil, nil)
		}()
	}
	wg.Wait()
	if peak.Load() != 1 {
		t.Fatal("concurrent requests")
	}
	for i := 1; i < len(starts); i++ {
		if starts[i].Sub(starts[i-1]) < 30*time.Millisecond {
			t.Fatal("spacing lost")
		}
	}
}
func TestGovernor429CoolsAllMirrorsAndHonorsRetryAfter(t *testing.T) {
	var calls atomic.Int32
	var event Event
	g := NewGovernor(func(e Event) { event = e })
	g.Backoff = time.Millisecond
	g.Interval = 0
	c := g.Wrap("site", testClient(func(context.Context, string, string, map[string]string, io.Reader) (*Response, error) {
		calls.Add(1)
		return &Response{Status: 429, Header: http.Header{"Retry-After": []string{"120"}}}, nil
	}))
	_, _ = c.Do(context.Background(), "GET", "https://a.test/p?token=SECRET", map[string]string{"Authorization": "SECRET"}, nil)
	if event.RetrySeconds < 120 {
		t.Fatal(event)
	}
	if _, err := c.Do(context.Background(), "GET", "https://b.test/", nil, nil); err != ErrBlocked || calls.Load() != 1 {
		t.Fatal("rate limit retried", err, calls.Load())
	}
}
func TestGovernor403OnlyCoolsFailedMirror(t *testing.T) {
	var calls atomic.Int32
	g := NewGovernor(nil)
	g.Interval = 0
	c := g.Wrap("site", testClient(func(context.Context, string, string, map[string]string, io.Reader) (*Response, error) {
		calls.Add(1)
		return &Response{Status: 403}, nil
	}))
	_, _ = c.Do(context.Background(), "GET", "https://a.test/", nil, nil)
	_, _ = c.Do(context.Background(), "GET", "https://b.test/", nil, nil)
	_, _ = c.Do(context.Background(), "GET", "https://a.test/", nil, nil)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}
func TestGovernorWaitRespectsCancellation(t *testing.T) {
	var calls atomic.Int32
	g := NewGovernor(nil)
	c := g.Wrap("site", testClient(func(context.Context, string, string, map[string]string, io.Reader) (*Response, error) {
		calls.Add(1)
		return &Response{Status: 200}, nil
	}))
	_, _ = c.Do(context.Background(), "GET", "https://a.test/", nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := c.Do(ctx, "GET", "https://a.test/", nil, nil); err != context.DeadlineExceeded || calls.Load() != 1 {
		t.Fatal(err)
	}
}
