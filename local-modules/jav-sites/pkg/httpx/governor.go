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

// Event 仅包含白名单诊断字段，严禁记录 URL、请求头、响应体或凭据。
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

// Governor 负责站点级串行节流、403 镜像冷却、429/503 全站退避冷却。
type Governor struct {
	mu       sync.Mutex
	states   map[string]*gate
	Interval time.Duration
	Backoff  time.Duration
	Now      func() time.Time
	Record   func(Event)
}

type gate struct {
	slot        chan struct{}
	next, until time.Time
	hosts       map[string]time.Time
	failures    int
}

// NewGovernor 创建默认节流器（1.5 秒串行间隔，1 分钟起步指数退避至 16 分钟）。
func NewGovernor(record func(Event)) *Governor {
	return &Governor{
		states:   map[string]*gate{},
		Interval: 1500 * time.Millisecond,
		Backoff:  time.Minute,
		Now:      time.Now,
		Record:   record,
	}
}

func (g *Governor) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Wrap 将任意 Client 包装到指定 site 的节流与冷却状态中。
func (g *Governor) Wrap(site string, client Client) Client {
	return &guarded{g: g, site: site, client: client}
}

// CooldownUntil 返回指定站点与主机当前冷却截止时间（用于诊断）。
func (g *Governor) CooldownUntil(site, host string) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.states[site]
	if s == nil {
		return time.Time{}
	}
	until := s.until
	if h := s.hosts[host]; h.After(until) {
		until = h
	}
	return until
}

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
	now := g.now()
	until := s.until
	if h := s.hosts[host]; h.After(until) {
		until = h
	}
	wait := s.next.Sub(now)
	g.mu.Unlock()

	if until.After(now) {
		c.record(host, 0, 0, "cooldown", until.Sub(now))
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

	start := g.now()
	resp, err := c.client.Do(ctx, method, raw, headers, body)
	elapsed := g.now().Sub(start)

	status := 0
	outcome := "network_error"
	retry := time.Duration(0)

	g.mu.Lock()
	finish := g.now()
	s.next = finish.Add(g.Interval)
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
				if d := at.Sub(finish); d > retry {
					retry = d
				}
			}
			if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
				s.until = finish.Add(retry)
			} else {
				s.hosts[host] = finish.Add(retry)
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
		c.g.Record(Event{
			Time:         c.g.now().UTC().Format(time.RFC3339),
			Event:        "http",
			Site:         c.site,
			Host:         host,
			Status:       status,
			DurationMS:   elapsed.Milliseconds(),
			Outcome:      outcome,
			RetrySeconds: int64(retry.Seconds()),
		})
	}
}
