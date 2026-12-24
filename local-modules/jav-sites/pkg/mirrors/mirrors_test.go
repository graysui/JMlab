package mirrors

import (
	"context"
	"io"
	"testing"

	"javsites/pkg/httpx"
)

type fakeClient struct {
	pages map[string]*httpx.Response
	calls []string
}

func (f *fakeClient) Do(_ context.Context, _ string, raw string, _ map[string]string, _ io.Reader) (*httpx.Response, error) {
	f.calls = append(f.calls, raw)
	if r, ok := f.pages[raw]; ok {
		return r, nil
	}
	return &httpx.Response{Status: 404, Body: []byte("not found"), URL: raw}, nil
}

func TestMirrorsSanitizeAndStickyFallback(t *testing.T) {
	got := ParseList(" https://missav.ai/ , bad/path, user:pw@bad.test, missav.ws ; missav.ai ")
	if len(got) != 2 || got[0] != "missav.ai" || got[1] != "missav.ws" {
		t.Fatalf("unexpected sanitized list: %v", got)
	}

	fc := &fakeClient{pages: map[string]*httpx.Response{
		"https://missav.ai/cn/new": {Status: 403, Body: []byte("Just a moment...")},
		"https://missav.ws/cn/new": {Status: 200, Body: []byte("ok-list")},
	}}
	set := New([]string{"missav.ai", "missav.ws"}, nil)
	resp, host, blocked := set.Fetch(context.Background(), fc, "/cn/new", nil, func(r *httpx.Response) bool {
		return r.Status == 200
	})
	if blocked || resp == nil || host != "missav.ws" {
		t.Fatalf("应回退到 missav.ws: resp=%v host=%q blocked=%v", resp, host, blocked)
	}
	if set.Preferred() != "missav.ws" {
		t.Fatalf("应记住粘性镜像 missav.ws, got %q", set.Preferred())
	}

	fc.calls = nil
	_, host2, blocked2 := set.Fetch(context.Background(), fc, "/cn/new", nil, func(r *httpx.Response) bool {
		return r.Status == 200
	})
	if blocked2 || host2 != "missav.ws" || len(fc.calls) != 1 {
		t.Fatalf("二次请求应直接命中粘性镜像而不请求其他镜像: host=%q calls=%v", host2, fc.calls)
	}
}
