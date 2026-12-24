package playback

import (
	"context"
	"errors"
	"github.com/graysui/JMlab/internal/module"
	"sync/atomic"
	"testing"
	"time"
)

func TestPendingDiscoveryPersistsPartialThenCompletesAutomatically(t *testing.T) {
	s, item := discoveryService(t)
	var calls atomic.Int32
	registerDiscovery(t, s, discoveryFixture{id: "pending-stream", discover: func(context.Context) ([]module.StreamCandidate, error) {
		if calls.Add(1) == 1 {
			return []module.StreamCandidate{{CandidateID: "fast", Protocol: "http"}}, &module.DiscoveryPendingError{RetryAfter: time.Millisecond}
		}
		return []module.StreamCandidate{{CandidateID: "fast", Protocol: "http"}, {CandidateID: "slow", Protocol: "http"}}, nil
	}})
	var pending *module.DiscoveryPendingError
	if err := s.DiscoverItemSources(context.Background(), item); !errors.As(err, &pending) {
		t.Fatal(err)
	}
	records, err := s.listSourceRecords(context.Background(), item.ID)
	if err != nil || len(records) != 1 {
		t.Fatal(len(records), err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		records, err = s.listSourceRecords(context.Background(), item.ID)
		s.discoveryMu.Lock()
		jobs := len(s.discoveryRetries)
		workers := s.retryWorkers
		s.discoveryMu.Unlock()
		if err == nil && len(records) == 2 && jobs == 0 && workers == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("slow source not persisted", calls.Load(), len(records), err)
}
func TestPendingRetryStopsAfterModuleReplacement(t *testing.T) {
	s, item := discoveryService(t)
	var calls atomic.Int32
	registerDiscovery(t, s, discoveryFixture{id: "pending-stream", discover: func(context.Context) ([]module.StreamCandidate, error) {
		calls.Add(1)
		return nil, &module.DiscoveryPendingError{RetryAfter: time.Second}
	}})
	_ = s.DiscoverItemSources(context.Background(), item)
	registerDiscovery(t, s, discoveryFixture{id: "pending-stream"})
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		s.discoveryMu.Lock()
		jobs, workers := len(s.discoveryRetries), s.retryWorkers
		s.discoveryMu.Unlock()
		if jobs == 0 && workers == 0 {
			if calls.Load() != 1 {
				t.Fatal("retired module called")
			}
			records, err := s.listSourceRecords(context.Background(), item.ID)
			if err != nil || len(records) != 0 {
				t.Fatal("replacement unexpectedly scanned", err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("stale retry not removed")
}
