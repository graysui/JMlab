package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

type stubClient struct {
	fn    func(ctx context.Context, method, rawURL string, header map[string]string) (*Response, error)
	calls atomic.Int32
}

func (s *stubClient) Do(ctx context.Context, method, rawURL string, header map[string]string, _ io.Reader) (*Response, error) {
	s.calls.Add(1)
	return s.fn(ctx, method, rawURL, header)
}

func TestGovernorCooldownAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var events []Event
	gov := NewGovernor(func(e Event) { events = append(events, e) })
	gov.Interval = 0
	gov.Backoff = time.Minute
	gov.Now = func() time.Time { return now }

	stub := &stubClient{
		fn: func(_ context.Context, _, raw string, _ map[string]string) (*Response, error) {
			hdr := http.Header{}
			hdr.Set("Retry-After", "180")
			return &Response{Status: 429, Header: hdr, Body: []byte("rate limited"), URL: raw}, nil
		},
	}
	c := gov.Wrap("missav", stub)

	resp, err := c.Do(context.Background(), "GET", "https://missav.ai/cn/new", nil, nil)
	if err != nil || resp.Status != 429 {
		t.Fatalf("首次请求应返回 429: resp=%v err=%v", resp, err)
	}
	// 全站冷却 180 秒期间，换另一个镜像也不得发上游请求
	_, err = c.Do(context.Background(), "GET", "https://missav.ws/cn/new", nil, nil)
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("冷却期应返回 ErrBlocked, got %v", err)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("冷却期不应发出第二个上游请求, calls=%d", stub.calls.Load())
	}

	// 推进时钟越过 180 秒后应恢复
	now = now.Add(181 * time.Second)
	stub.fn = func(_ context.Context, _, raw string, _ map[string]string) (*Response, error) {
		return &Response{Status: 200, Body: []byte("ok"), URL: raw}, nil
	}
	resp, err = c.Do(context.Background(), "GET", "https://missav.ws/cn/new", nil, nil)
	if err != nil || resp.Status != 200 {
		t.Fatalf("冷却结束后应恢复请求: resp=%v err=%v", resp, err)
	}
	if len(events) < 3 || events[1].Outcome != "cooldown" {
		t.Fatalf("应记录 cooldown 事件: %+v", events)
	}
}

func TestGovernor403OnlyCoolsHost(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	gov := NewGovernor(nil)
	gov.Interval = 0
	gov.Backoff = time.Minute
	gov.Now = func() time.Time { return now }

	stub := &stubClient{
		fn: func(_ context.Context, _, raw string, _ map[string]string) (*Response, error) {
			if raw == "https://missav.ai/cn/new" {
				return &Response{Status: 403, Body: []byte("Just a moment..."), URL: raw}, nil
			}
			return &Response{Status: 200, Body: []byte("ok"), URL: raw}, nil
		},
	}
	c := gov.Wrap("missav", stub)

	if _, err := c.Do(context.Background(), "GET", "https://missav.ai/cn/new", nil, nil); err != nil {
		t.Fatal(err)
	}
	// 同主机 missav.ai 冷却
	if _, err := c.Do(context.Background(), "GET", "https://missav.ai/cn/new", nil, nil); !errors.Is(err, ErrBlocked) {
		t.Fatalf("403 主机应冷却, got %v", err)
	}
	// 备用镜像 missav.ws 不受 403 主机冷却影响
	resp, err := c.Do(context.Background(), "GET", "https://missav.ws/cn/new", nil, nil)
	if err != nil || resp.Status != 200 {
		t.Fatalf("备用镜像应可访问: resp=%v err=%v", resp, err)
	}
}

func TestProxyValidation(t *testing.T) {
	if _, err := New(Options{Proxy: "ftp://127.0.0.1:21"}); err == nil {
		t.Fatal("不支持的代理协议应报错")
	}
	if _, err := New(Options{Proxy: "http://127.0.0.1:7890", Browser: true}); err != nil {
		t.Fatalf("合法 HTTP 代理应成功创建: %v", err)
	}
	if _, err := New(Options{Proxy: "socks5://127.0.0.1:7891", Browser: true}); err != nil {
		t.Fatalf("合法 SOCKS5 代理应成功创建: %v", err)
	}
}
