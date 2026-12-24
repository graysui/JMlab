package httpx

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Event deliberately excludes URLs, headers, bodies and arbitrary error text.
type Event struct {
	Time         string `json:"time"`
	Event        string `json:"event"`
	Site         string `json:"site"`
	Code         string `json:"code,omitempty"`
	Host         string `json:"host,omitempty"`
	Status       int    `json:"status,omitempty"`
	DurationMS   int64  `json:"durationMs,omitempty"`
	Outcome      string `json:"outcome"`
	RetrySeconds int64  `json:"retrySeconds,omitempty"`
}
type Governor struct {
	mu       sync.Mutex
	states   map[string]*gate
	Interval time.Duration
	Backoff  time.Duration
	Record   func(Event)
}
type gate struct {
	slot        chan struct{}
	next, until time.Time
	hosts       map[string]time.Time
	failures    int
}

func NewGovernor(record func(Event)) *Governor {
	return &Governor{states: map[string]*gate{}, Interval: 1500 * time.Millisecond, Backoff: time.Minute, Record: record}
}
func (g *Governor) Wrap(site string, client Client) Client { return &guarded{g, site, client} }

type guarded struct {
	g      *Governor
	site   string
	client Client
}

func (c *guarded) Do(ctx context.Context, method, raw string, headers map[string]string, body io.Reader) (*Response, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	g := c.g
	g.mu.Lock()
	s := g.states[c.site]
	if s == nil {
		s = &gate{slot: make(chan struct{}, 1), hosts: map[string]time.Time{}}
		g.states[c.site] = s
	}
	g.mu.Unlock()
	select {
	case s.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-s.slot }()
	g.mu.Lock()
	now := time.Now()
	until := s.until
	if s.hosts[host].After(until) {
		until = s.hosts[host]
	}
	wait := time.Until(s.next)
	g.mu.Unlock()
	if until.After(now) {
		c.record(host, 0, 0, "cooldown", time.Until(until))
		return nil, ErrBlocked
	}
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	start := time.Now()
	resp, err := c.client.Do(ctx, method, raw, headers, body)
	elapsed := time.Since(start)
	status := 0
	outcome := "network_error"
	retry := time.Duration(0)
	g.mu.Lock()
	interval := g.Interval
	if c.site == "javdb" {
		interval = 100 * time.Millisecond
	}
	s.next = time.Now().Add(interval)
	if resp != nil {
		status = resp.Status
		outcome = "response"
		if Blocked(resp) {
			outcome = "blocked"
			s.failures++
			retry = g.Backoff * time.Duration(1<<min(s.failures-1, 4))
			if v, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && v > 0 {
				retry = max(retry, time.Duration(min(v, 86400))*time.Second)
			} else if at, e := http.ParseTime(resp.Header.Get("Retry-After")); e == nil {
				retry = max(retry, time.Until(at))
			}
			if status == 429 || status == 503 {
				s.until = time.Now().Add(retry)
			} else {
				s.hosts[host] = time.Now().Add(retry)
			}
		} else if status >= 200 && status < 400 {
			s.failures = 0
		}
	}
	g.mu.Unlock()
	c.record(host, status, elapsed, outcome, retry)
	return resp, err
}
func (c *guarded) record(host string, status int, elapsed time.Duration, outcome string, retry time.Duration) {
	if c.g.Record != nil {
		c.g.Record(Event{Time: time.Now().UTC().Format(time.RFC3339), Event: "http", Site: c.site, Host: host, Status: status, DurationMS: elapsed.Milliseconds(), Outcome: outcome, RetrySeconds: int64(retry.Seconds())})
	}
}
