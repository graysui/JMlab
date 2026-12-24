package jmlab

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"javsites/pkg/httpx"
)

type stubRuntime struct {
	mirror string
	closed atomic.Bool
}

func (s *stubRuntime) Capabilities() Capabilities {
	return Capabilities{SupportedTypes: []string{"movie"}, SupportsSearch: true, SupportsRankings: true, SupportsStreams: true}
}
func (s *stubRuntime) Search(context.Context, SearchRequest) (SearchResponse, error) {
	return SearchResponse{Items: []MediaSummary{{SourceID: s.mirror, Title: s.mirror, ItemType: "movie"}}, Total: 1}, nil
}
func (s *stubRuntime) Detail(context.Context, DetailRequest) (MediaDetail, error) {
	return MediaDetail{}, ErrNotFound
}
func (s *stubRuntime) Rankings(context.Context, RankingsRequest) (RankingsResponse, error) {
	return RankingsResponse{}, httpx.ErrBlocked
}
func (s *stubRuntime) Discover(context.Context, DiscoverRequest) (DiscoverResponse, error) {
	return DiscoverResponse{}, nil
}
func (s *stubRuntime) Resolve(context.Context, ResolveRequest) (ResolvedStream, error) {
	return ResolvedStream{}, ErrNotFound
}
func (s *stubRuntime) Probe(context.Context, ProbeRequest) (ProbeResponse, error) {
	return ProbeResponse{Healthy: true, StatusCode: 200}, nil
}
func (s *stubRuntime) Action(context.Context, string, ActionRequest) (ActionResult, error) {
	return ActionResult{Message: "ok"}, nil
}
func (s *stubRuntime) Close() { s.closed.Store(true) }

func TestServerAuthConfigIsolationAndBusinessError(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer("secret-token", dir, func(raw map[string]any, _ *httpx.Governor, _ *Journal) (string, Runtime, error) {
		m := ConfigStr(raw, "mirror")
		return m, &stubRuntime{mirror: m}, nil
	})
	defer srv.Close()

	// 1. 无 Bearer 被拒 401
	req := httptest.NewRequest("GET", "/api/v1/caps", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无 Bearer 应返回 401, got %d", rec.Code)
	}

	// 2. 两份不同配置互不污染
	for _, mirror := range []string{"a.example", "b.example"} {
		cfgHeader := base64.StdEncoding.EncodeToString([]byte(`{"mirror":"` + mirror + `"}`))
		req := httptest.NewRequest("POST", "/api/v1/search", bytes.NewBufferString(`{"query":"x","itemType":"movie","page":1}`))
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("X-JMlab-Module-Config", cfgHeader)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("search status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out SearchResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Items) != 1 || out.Items[0].SourceID != mirror {
			t.Fatalf("配置隔离失败: want %q, got %+v", mirror, out)
		}
	}

	// 3. 上游 ErrBlocked 映射为 424（不触发宿主熔断）
	req = httptest.NewRequest("POST", "/api/v1/rankings", bytes.NewBufferString(`{"rankingType":"new","period":"all","page":1}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusFailedDependency {
		t.Fatalf("ErrBlocked 应映射为 424, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. 日志落盘与 logs 动作读取
	srv.Journal().Record(httpx.Event{Time: "2026-12-09T00:00:00Z", Event: "http", Site: "missav", Host: "missav.ai", Status: 200, Outcome: "response"})
	req = httptest.NewRequest("POST", "/api/v1/actions/logs", bytes.NewBufferString(`{"input":{}}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "missav.ai") {
		t.Fatalf("logs 动作异常: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "requests.jsonl")); err != nil {
		t.Fatalf("requests.jsonl 未写入: %v", err)
	}
}

func TestJobQueueDedupPendingAndClose(t *testing.T) {
	q := NewJobQueue[string](4, 1, 2*time.Second)
	defer q.Close()

	release := make(chan struct{})
	var runs atomic.Int32
	fn := func(ctx context.Context) (string, error) {
		runs.Add(1)
		select {
		case <-release:
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, _, completed, pending := q.Submit(shortCtx, "slug-1", fn)
	if completed || !pending {
		t.Fatalf("短超时应返回 pending: completed=%v pending=%v", completed, pending)
	}
	if !q.InFlight("slug-1") {
		t.Fatal("任务应在后台保持运行")
	}

	close(release)
	val, err, completed, pending := q.Submit(context.Background(), "slug-1", fn)
	if err != nil || !completed || pending || val != "done" {
		t.Fatalf("二次提交应复用同一任务并完成: val=%q err=%v completed=%v pending=%v", val, err, completed, pending)
	}
	if runs.Load() != 1 {
		t.Fatalf("同 key 任务应只执行一次, got %d", runs.Load())
	}
}
