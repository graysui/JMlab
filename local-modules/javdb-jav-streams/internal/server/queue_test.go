package server

import (
	"context"
	"fmt"
	"javdbjav/internal/sites"
	"testing"
	"time"
)

func TestSlowLookupSurvivesDiscoverBudget(t *testing.T) {
	completed := make(chan struct{})
	f := &fakeSite{name: "missav", lookup: func(ctx context.Context, c string) (*sites.Result, error) {
		select {
		case <-time.After(2100 * time.Millisecond):
			close(completed)
			return hit("missav", "https://cdn.test/a.m3u8", false)(ctx, c)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	s := NewStreams([]sites.Site{f}, 0)
	defer s.stop()
	if got := s.Discover(context.Background(), "ABC-123"); len(got) != 0 || !s.Pending("ABC-123") {
		t.Fatal(got)
	}
	select {
	case <-completed:
	case <-time.After(time.Second):
		t.Fatal("slow job cancelled")
	}
	got := s.Discover(context.Background(), "ABC-123")
	if len(got) != 1 || s.Pending("ABC-123") || f.lookups.Load() != 1 {
		t.Fatal(got, f.lookups.Load())
	}
}
func TestQueueBoundedAndCancelledOnRetirement(t *testing.T) {
	started := make(chan struct{}, 2)
	f := &fakeSite{name: "jable", lookup: func(ctx context.Context, _ string) (*sites.Result, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := NewStreams([]sites.Site{f}, 0)
	for i := 0; i < 600; i++ {
		s.enqueue(f, fmt.Sprintf("abc-%03d", i))
	}
	s.jobMu.Lock()
	n := len(s.jobs)
	s.jobMu.Unlock()
	if n > 512 {
		t.Fatal(n)
	}
	s.stop()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		s.jobMu.Lock()
		n = len(s.jobs)
		s.jobMu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("retired queue did not drain")
}
