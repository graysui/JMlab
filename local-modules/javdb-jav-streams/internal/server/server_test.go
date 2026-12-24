package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"javdbjav/internal/httpx"
	"javdbjav/internal/javdb"
	"javdbjav/internal/sites"
)

const testToken = "tok-abcdefghijklmnop"

// testServer 创建一个使用假依赖的服务，记录每次 newRuntime 收到的配置。
func testServer(t *testing.T, build func(Config) (*runtime, error)) (*Server, http.Handler) {
	t.Helper()
	s := New(testToken)
	if build != nil {
		s.newRuntime = build
	}
	return s, s.Handler()
}

func fakeRuntime(api API, streams *Streams) func(Config) (*runtime, error) {
	return func(cfg Config) (*runtime, error) {
		return &runtime{meta: NewMeta(api, streams), streams: streams, cfg: cfg, fp: cfg.Fingerprint()}, nil
	}
}

func call(h http.Handler, method, path, body, config string, auth bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth {
		req.Header.Set("Authorization", "Bearer "+testToken)
	}
	if config != "" {
		req.Header.Set("X-JMlab-Module-Config", base64.StdEncoding.EncodeToString([]byte(config)))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func body[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("响应不是有效 JSON: %v\n%s", err, rec.Body.String())
	}
	return v
}

func TestAuthRequiredOnEveryRoute(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, NewStreams(nil, 0)))
	routes := [][2]string{
		{"GET", "/api/v1/caps"}, {"POST", "/api/v1/search"}, {"POST", "/api/v1/detail"}, {"POST", "/api/v1/rankings"},
		{"POST", "/api/v1/stream/discover"}, {"POST", "/api/v1/stream/resolve"}, {"POST", "/api/v1/stream/probe"},
		{"POST", "/api/v1/actions/login"},
	}
	for _, r := range routes {
		if rec := call(h, r[0], r[1], "{}", "", false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s 无 Bearer 应为 401，得到 %d", r[0], r[1], rec.Code)
		}
		req := httptest.NewRequest(r[0], r[1], strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer wrong-token")
		req.Header.Set("X-JMlab-Module-ID", "javdb-jav-streams") // 仅是标识，不能代替认证
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s 错误令牌应为 401，得到 %d", r[0], r[1], rec.Code)
		}
	}
}

func TestEmptyTokenRejectsEverything(t *testing.T) {
	h := New("").Handler()
	req := httptest.NewRequest("GET", "/api/v1/caps", nil)
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("令牌为空时不应放行: %d", rec.Code)
	}
}

func TestCapsMatchHostRequirements(t *testing.T) {
	_, h := testServer(t, nil)
	rec := call(h, "GET", "/api/v1/caps", "", "", true)
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	caps := body[capsResponse](t, rec)
	if !caps.SupportsStreams || !caps.SupportsRankings || !caps.SupportsSearch {
		t.Errorf("%+v", caps)
	}
	if len(caps.SupportedTypes) != 1 || caps.SupportedTypes[0] != "movie" {
		t.Errorf("SupportedTypes = %v", caps.SupportedTypes)
	}
	if strings.Join(caps.AvailableRankingTypes, ",") != "censored,top250" {
		t.Errorf("AvailableRankingTypes = %v", caps.AvailableRankingTypes)
	}
}

func TestCapsDoNotNeedConfigOrUpstream(t *testing.T) {
	built := false
	_, h := testServer(t, func(Config) (*runtime, error) { built = true; return nil, errors.New("不应构造") })
	if rec := call(h, "GET", "/api/v1/caps", "", "", true); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if built {
		t.Error("caps 不应构造上游客户端")
	}
}

func TestDiscoverEmptyIsArrayNotNull(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, NewStreams([]sites.Site{&fakeSite{name: "jable", lookup: miss}}, 0)))
	rec := call(h, "POST", "/api/v1/stream/discover", `{"title":"ABC-123","providerIds":{"code":"ABC-123"}}`, "{}", true)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"candidates":[]`) {
		t.Fatalf("没有资源时必须返回 candidates:[]，得到 %s", rec.Body.String())
	}
}

func TestDiscoverReturnsHLSCandidatesWithPayload(t *testing.T) {
	streams := NewStreams([]sites.Site{
		&fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false)},
		&fakeSite{name: "missav", lookup: hit("missav", "https://cdn/m.m3u8", true)},
	}, 0)
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, streams))
	rec := call(h, "POST", "/api/v1/stream/discover", `{"itemId":"x","title":"无关标题","providerIds":{"code":"ABC-123"}}`, "{}", true)
	got := body[struct{ Candidates []streamCandidate }](t, rec)
	if len(got.Candidates) != 2 {
		t.Fatalf("%+v", got)
	}
	for _, c := range got.Candidates {
		if c.Protocol != "hls" || c.EncryptedPayload == "" || c.CandidateID == "" || c.IsPreview {
			t.Errorf("%+v", c)
		}
		if strings.Contains(c.EncryptedPayload, ".m3u8") {
			t.Errorf("payload 不能含流地址: %s", c.EncryptedPayload)
		}
	}
	if got.Candidates[0].Label != "MissAV（中字）" {
		t.Errorf("中字应排第一: %+v", got.Candidates[0])
	}
}

func TestDiscoverUsesCodeFromProviderIDsNotTitle(t *testing.T) {
	var seen []string
	var mu sync.Mutex
	site := &fakeSite{name: "jable", lookup: func(_ context.Context, code string) (*sites.Result, error) {
		mu.Lock()
		seen = append(seen, code)
		mu.Unlock()
		return nil, sites.ErrNotFound
	}}
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, NewStreams([]sites.Site{site}, 0)))
	call(h, "POST", "/api/v1/stream/discover", `{"title":"XYZ-999 标题里的别的番号","providerIds":{"code":"ABC-123"}}`, "{}", true)
	if len(seen) != 1 || seen[0] != "abc-123" {
		t.Fatalf("应使用 providerIds.code: %v", seen)
	}
}

func TestResolveReturnsHeadersAndExpiry(t *testing.T) {
	site := &fakeSite{name: "missav", lookup: hit("missav", "https://cdn/m.m3u8", false)}
	site.refresh = func(_ context.Context, page string) (*sites.Result, error) {
		return &sites.Result{Site: "missav", PageURL: page, StreamURL: "https://surrit.com/x/playlist.m3u8", Headers: map[string]string{"Referer": "https://missav.ai/", "Origin": "https://missav.ai"}}, nil
	}
	streams := NewStreams([]sites.Site{site}, 0)
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, streams))
	cand := streams.Discover(context.Background(), "ABC-123")[0]
	payload, _ := json.Marshal(cand.Payload)
	rec := call(h, "POST", "/api/v1/stream/resolve", `{"candidateId":"missav","encryptedPayload":`+string(payload)+`}`, "{}", true)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	res := body[struct {
		StreamURL       string            `json:"streamUrl"`
		Protocol        string            `json:"protocol"`
		RequiredHeaders map[string]string `json:"requiredHeaders"`
		ExpiresAt       string            `json:"expiresAt"`
	}](t, rec)
	if res.Protocol != "hls" || res.StreamURL == "" {
		t.Errorf("%+v", res)
	}
	exp, err := time.Parse(time.RFC3339, res.ExpiresAt)
	if err != nil || time.Until(exp) < 100*time.Minute || time.Until(exp) > 121*time.Minute {
		t.Errorf("默认有效期应约 120 分钟: %v %v", exp, err)
	}
}

func TestResolveRequiredHeadersForMissAV(t *testing.T) {
	streams := NewStreams([]sites.Site{&fakeSite{name: "missav", lookup: func(_ context.Context, code string) (*sites.Result, error) {
		return &sites.Result{Site: "missav", PageURL: "https://missav.ai/" + code, StreamURL: "https://surrit.com/x.m3u8", Headers: map[string]string{"Referer": "https://missav.ai/", "Origin": "https://missav.ai"}}, nil
	}}}, 0)
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, streams))
	cand := streams.Discover(context.Background(), "ABC-123")[0]
	payload, _ := json.Marshal(cand.Payload)
	rec := call(h, "POST", "/api/v1/stream/resolve", `{"candidateId":"missav","encryptedPayload":`+string(payload)+`}`, "{}", true)
	var res struct {
		RequiredHeaders map[string]string `json:"requiredHeaders"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.RequiredHeaders["Referer"] != "https://missav.ai/" || res.RequiredHeaders["Origin"] != "https://missav.ai" {
		t.Fatalf("MissAV 需要 Referer 和 Origin 交给宿主中继: %v", res.RequiredHeaders)
	}
	if len(res.RequiredHeaders) > 12 {
		t.Error("宿主限制请求头不超过 12 个")
	}
}

func TestResolveFailureIsNon2xx(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, NewStreams([]sites.Site{&fakeSite{name: "jable", lookup: miss}}, 0)))
	rec := call(h, "POST", "/api/v1/stream/resolve", `{"candidateId":"jable","encryptedPayload":"garbage"}`, "{}", true)
	if rec.Code < 400 {
		t.Fatalf("失败不能返回 2xx: %d", rec.Code)
	}
}

func TestProbeReturnsHealthResult(t *testing.T) {
	site := &fakeSite{name: "jable", lookup: miss, refresh: func(_ context.Context, page string) (*sites.Result, error) {
		return &sites.Result{Site: "jable", PageURL: page, StreamURL: "https://cdn/x.m3u8"}, nil
	}}
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, NewStreams([]sites.Site{site}, 0)))
	payload, _ := json.Marshal(candidatePayload{Site: "jable", Page: "https://jable.tv/videos/abc-123/", Code: "abc-123"})
	quoted, _ := json.Marshal(string(payload))
	rec := call(h, "POST", "/api/v1/stream/probe", `{"candidateId":"jable","encryptedPayload":`+string(quoted)+`}`, "{}", true)
	res := body[struct {
		Healthy    bool  `json:"healthy"`
		StatusCode int   `json:"statusCode"`
		DurationMs int64 `json:"durationMs"`
	}](t, rec)
	if !res.Healthy || res.StatusCode != 200 {
		t.Errorf("%+v", res)
	}
}

func TestRankingsResponseShape(t *testing.T) {
	api := &fakeAPI{rankings: func(string) ([]javdb.Movie, error) { return movies(3, 1), nil }, detail: okDetail}
	_, h := testServer(t, fakeRuntime(api, nil))
	rec := call(h, "POST", "/api/v1/rankings", `{"rankingType":"censored","period":"weekly","page":1}`, "{}", true)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	got := body[struct {
		RankingType string         `json:"rankingType"`
		Period      string         `json:"period"`
		ObservedAt  string         `json:"observedAt"`
		Items       []mediaSummary `json:"items"`
	}](t, rec)
	if got.RankingType != "censored" || got.Period != "weekly" || len(got.Items) != 3 {
		t.Fatalf("%+v", got)
	}
	if _, err := time.Parse(time.RFC3339, got.ObservedAt); err != nil {
		t.Errorf("observedAt 应为 RFC3339: %v", err)
	}
	for i, it := range got.Items {
		if it.ItemType != "movie" || it.SourceID == "" || it.Rank != i+1 || it.ProviderIDs["code"] == "" {
			t.Errorf("items[%d] = %+v", i, it)
		}
	}
}

func TestRankingsEmptyPageIsEmptyArray(t *testing.T) {
	api := &fakeAPI{rankings: func(string) ([]javdb.Movie, error) { return movies(3, 1), nil }, detail: okDetail}
	_, h := testServer(t, fakeRuntime(api, nil))
	rec := call(h, "POST", "/api/v1/rankings", `{"rankingType":"censored","period":"daily","page":2}`, "{}", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("第 2 页应为 items:[]: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRankingsInvalidTypeIs400(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, nil))
	if rec := call(h, "POST", "/api/v1/rankings", `{"rankingType":"nope","period":"daily","page":1}`, "{}", true); rec.Code != 400 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestTop250AuthFailureIsReadableAndNot401(t *testing.T) {
	api := &fakeAPI{top250: func(int, int) ([]javdb.Movie, error) { return nil, javdb.ErrAuthRequired }, detail: okDetail}
	_, h := testServer(t, fakeRuntime(api, nil))
	rec := call(h, "POST", "/api/v1/rankings", `{"rankingType":"top250","period":"all","page":1}`, "{}", true)
	if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
		t.Fatalf("JavDB 登录失效不能用 401/403：宿主会把它当作模块连接认证失败并暂停整个来源: %d", rec.Code)
	}
	if rec.Code >= 500 {
		t.Fatalf("JavDB 登录失效不能用 5xx：连续 3 次 5xx 会触发宿主连接熔断并停止模块: %d", rec.Code)
	}
	if rec.Code != http.StatusFailedDependency {
		t.Fatalf("上游登录失效期望 424 Failed Dependency，得到 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "重新登录") {
		t.Errorf("应给出可读原因: %s", rec.Body.String())
	}
}

func TestDetailResponseShape(t *testing.T) {
	api := &fakeAPI{detail: func(id string) (javdb.Movie, error) {
		return javdb.Movie{
			"id": id, "number": "ABC-123", "title": "某作品", "duration": float64(90), "score": float64(4),
			"release_date": "2024-02-03", "maker_name": "片商",
			"actors":    []any{map[string]any{"id": "A1", "name": "演员"}},
			"cover_url": "https://x.example/tok/covers/nq/NQ9Y6N.jpg",
		}, nil
	}}
	_, h := testServer(t, fakeRuntime(api, nil))
	rec := call(h, "POST", "/api/v1/detail", `{"sourceId":"NQ9Y6N"}`, "{}", true)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	d := body[mediaDetail](t, rec)
	if d.SourceID != "NQ9Y6N" || d.ItemType != "movie" || !d.IsAdult {
		t.Errorf("%+v", d)
	}
	if d.RuntimeSeconds == nil || *d.RuntimeSeconds != 5400 {
		t.Errorf("RuntimeSeconds = %v", d.RuntimeSeconds)
	}
	if d.Rating == nil || *d.Rating != 8 {
		t.Errorf("Rating = %v", d.Rating)
	}
	if len(d.Images) == 0 || d.Images[0].Type != "poster" || d.Images[0].Priority != 1 {
		t.Errorf("Images = %+v", d.Images)
	}
	if d.ProviderIDs["code"] != "ABC-123" {
		t.Errorf("ProviderIDs = %v", d.ProviderIDs)
	}
}

func TestDetailRejectsEmptySourceID(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, nil))
	if rec := call(h, "POST", "/api/v1/detail", `{"sourceId":"  "}`, "{}", true); rec.Code != 400 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestSearchShape(t *testing.T) {
	api := &fakeAPI{search: func(string) ([]javdb.Movie, error) { return movies(2, 1), nil }, detail: okDetail}
	_, h := testServer(t, fakeRuntime(api, nil))
	rec := call(h, "POST", "/api/v1/search", `{"query":"abc","itemType":"movie","page":1,"pageSize":20}`, "{}", true)
	got := body[struct {
		Items []mediaSummary `json:"items"`
		Total int            `json:"total"`
	}](t, rec)
	if len(got.Items) != 2 || got.Total != 2 {
		t.Fatalf("%+v", got)
	}
	rec = call(h, "POST", "/api/v1/search", `{"query":"","page":1,"pageSize":20}`, "{}", true)
	if !strings.Contains(rec.Body.String(), `"items":[]`) || !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Errorf("空搜索应返回 items:[] total:0: %s", rec.Body.String())
	}
}

func TestMalformedBodyIs400(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, NewStreams(nil, 0)))
	for _, path := range []string{"/api/v1/search", "/api/v1/detail", "/api/v1/rankings", "/api/v1/stream/discover", "/api/v1/stream/resolve", "/api/v1/stream/probe"} {
		if rec := call(h, "POST", path, "{not json", "{}", true); rec.Code != 400 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func TestOversizedBodyRejected(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, nil))
	big := `{"query":"` + strings.Repeat("a", maxRequestBody+10) + `"}`
	if rec := call(h, "POST", "/api/v1/search", big, "{}", true); rec.Code < 400 {
		t.Fatalf("超大请求应被拒绝: %d", rec.Code)
	}
}

func TestBadConfigHeaderIs400(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, nil))
	req := httptest.NewRequest("POST", "/api/v1/search", strings.NewReader(`{"query":"a"}`))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-JMlab-Module-Config", "!!!not-base64!!!")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("%d", rec.Code)
	}
}

// ---- 配置隔离 ----

func TestEachConfigGetsItsOwnRuntime(t *testing.T) {
	var mu sync.Mutex
	var hosts []string
	s, h := testServer(t, func(cfg Config) (*runtime, error) {
		mu.Lock()
		hosts = append(hosts, cfg.JavdbHost)
		mu.Unlock()
		return &runtime{meta: NewMeta(&fakeAPI{search: func(string) ([]javdb.Movie, error) {
			return []javdb.Movie{{"id": "H", "number": "ABC-001", "title": "来自 " + cfg.JavdbHost}}, nil
		}, detail: okDetail}, nil), cfg: cfg, fp: cfg.Fingerprint()}, nil
	})
	a := call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"javdbHost":"https://a.example"}`, true)
	b := call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"javdbHost":"https://b.example"}`, true)
	if !strings.Contains(a.Body.String(), "https://a.example") || strings.Contains(a.Body.String(), "https://b.example") {
		t.Errorf("A 的结果被污染: %s", a.Body.String())
	}
	if !strings.Contains(b.Body.String(), "https://b.example") || strings.Contains(b.Body.String(), "https://a.example") {
		t.Errorf("B 的结果被污染: %s", b.Body.String())
	}
	call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"javdbHost":"https://a.example"}`, true)
	if len(hosts) != 2 {
		t.Errorf("相同配置应复用 runtime，构造了 %d 次: %v", len(hosts), hosts)
	}
	_ = s
}

func TestConcurrentRequestsWithDifferentConfigsDoNotMix(t *testing.T) {
	_, h := testServer(t, func(cfg Config) (*runtime, error) {
		return &runtime{meta: NewMeta(&fakeAPI{search: func(string) ([]javdb.Movie, error) {
			time.Sleep(5 * time.Millisecond)
			return []javdb.Movie{{"id": "H", "number": "ABC-001", "title": "T:" + cfg.SessionToken}}, nil
		}, detail: okDetail}, nil), cfg: cfg, fp: cfg.Fingerprint()}, nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tok := "token" + string(rune('A'+i%4))
			rec := call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"sessionToken":"`+tok+`"}`, true)
			if !strings.Contains(rec.Body.String(), "T:"+tok) {
				t.Errorf("请求 %d 期望 %s，得到 %s", i, tok, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
}

func TestRuntimeCacheIsBounded(t *testing.T) {
	s, h := testServer(t, fakeRuntime(&fakeAPI{search: func(string) ([]javdb.Movie, error) { return nil, nil }}, nil))
	for i := 0; i < 30; i++ {
		call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"sessionToken":"t`+string(rune('a'+i))+`"}`, true)
	}
	s.mu.Lock()
	n := len(s.runtimes)
	s.mu.Unlock()
	if n > 4 {
		t.Fatalf("runtime 缓存应有上限，当前 %d", n)
	}
}

func TestConfigChangeDoesNotAffectInFlightRequest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	_, h := testServer(t, func(cfg Config) (*runtime, error) {
		return &runtime{meta: NewMeta(&fakeAPI{search: func(string) ([]javdb.Movie, error) {
			if cfg.SessionToken == "old" {
				close(started)
				<-release
			}
			return []javdb.Movie{{"id": "H", "number": "ABC-001", "title": "T:" + cfg.SessionToken}}, nil
		}, detail: okDetail}, nil), cfg: cfg, fp: cfg.Fingerprint()}, nil
	})
	oldDone := make(chan string, 1)
	go func() {
		oldDone <- call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"sessionToken":"old"}`, true).Body.String()
	}()
	<-started
	fresh := call(h, "POST", "/api/v1/search", `{"query":"x"}`, `{"sessionToken":"new"}`, true).Body.String()
	close(release)
	old := <-oldDone
	if !strings.Contains(fresh, "T:new") {
		t.Errorf("新配置的请求应使用新实例: %s", fresh)
	}
	if !strings.Contains(old, "T:old") {
		t.Errorf("旧请求应继续使用旧实例，不被新配置覆盖: %s", old)
	}
}

// ---- 动作 ----

func actionBody(rec *httptest.ResponseRecorder) actionResult {
	var r actionResult
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	return r
}

func TestLoginWithoutCredentialsGivesGuidance(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, nil))
	rec := call(h, "POST", "/api/v1/actions/login", `{"input":{}}`, `{}`, true)
	res := actionBody(rec)
	if rec.Code != 200 || len(res.ConfigPatch) != 0 || !strings.Contains(res.Message, "用户名和密码") {
		t.Fatalf("%d %+v", rec.Code, res)
	}
}

func TestUnknownActionIs404(t *testing.T) {
	_, h := testServer(t, fakeRuntime(&fakeAPI{}, nil))
	if rec := call(h, "POST", "/api/v1/actions/nope", `{"input":{}}`, `{}`, true); rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
}

// loginServer 起一个假 JavDB，返回其 URL。
func loginServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	serversMu.Lock()
	servers[srv.URL] = srv
	serversMu.Unlock()
	return srv.URL
}

func TestLoginSuccessReturnsTokenOnlyInConfigPatch(t *testing.T) {
	var gotForm string
	url := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotForm = r.PostForm.Get("username") + "/" + r.PostForm.Get("password")
		_, _ = w.Write([]byte(`{"success":1,"data":{"token":"SECRET-JWT-VALUE"}}`))
	})
	res := doLoginWith(t, url, "alice", "s3cret-pass")
	if gotForm != "alice/s3cret-pass" {
		t.Errorf("上游收到的账号密码 = %q", gotForm)
	}
	if res.ConfigPatch["sessionToken"] != "SECRET-JWT-VALUE" {
		t.Fatalf("token 应通过 configPatch 交给宿主保存: %+v", res)
	}
	// 宿主会过滤 values/items 中的秘密字段，但我们自己也不能把 token 或密码放进文本。
	text, _ := json.Marshal(res.Values)
	for _, secret := range []string{"SECRET-JWT-VALUE", "s3cret-pass"} {
		if strings.Contains(res.Message, secret) || strings.Contains(string(text), secret) {
			t.Errorf("响应文本不应含 %q", secret)
		}
	}
	if !strings.Contains(res.Message, "一个会话") {
		t.Errorf("应提示账号单会话会挤掉手机: %q", res.Message)
	}
}

func TestLoginFailureDoesNotLeakPasswordAndHasNoPatch(t *testing.T) {
	url := loginServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":0,"action":"LoginFailed","message":"帳號或密碼錯誤"}`))
	})
	res := doLoginWith(t, url, "alice", "hunter2-password")
	if len(res.ConfigPatch) != 0 {
		t.Fatalf("登录失败不能写 token: %+v", res.ConfigPatch)
	}
	if strings.Contains(res.Message, "hunter2-password") {
		t.Errorf("消息泄露密码: %q", res.Message)
	}
	if !strings.Contains(res.Message, "登录失败") {
		t.Errorf("%q", res.Message)
	}
}

// tlsTrust 把 httptest 的 TLS 客户端（信任自签证书）适配成 httpx.Client。
type tlsTrust struct{ c *http.Client }

func (s tlsTrust) Do(ctx context.Context, method, rawURL string, header map[string]string, body io.Reader) (*httpx.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := s.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return &httpx.Response{Status: resp.StatusCode, Body: data, URL: rawURL, Header: resp.Header}, nil
}

// doLoginWith 用 TLS 假服务调用真实的 doLogin 分支，只替换 HTTP 传输以信任自签证书。
func doLoginWith(t *testing.T, srvURL, user, pass string) actionResult {
	t.Helper()
	client, err := javdb.New(javdb.Config{Host: srvURL}, tlsTrust{trustedClientFor(t, srvURL)})
	if err != nil {
		t.Fatal(err)
	}
	return doLogin(context.Background(), Config{JavdbHost: srvURL, Username: user, Password: pass}, client)
}

// trustedClientFor 返回信任测试服务器证书的客户端。loginServer 创建的服务器记录在 servers 中。
func trustedClientFor(t *testing.T, srvURL string) *http.Client {
	t.Helper()
	serversMu.Lock()
	defer serversMu.Unlock()
	if s, ok := servers[srvURL]; ok {
		return s.Client()
	}
	t.Fatalf("没有找到测试服务器 %s", srvURL)
	return nil
}

var (
	serversMu sync.Mutex
	servers   = map[string]*httptest.Server{}
)

// doCheckWith 直接调用 doCheck，使用假 API 和假站点。
func doCheckWith(ctx context.Context, cfg Config, api API, streams *Streams) actionResult {
	return doCheck(ctx, cfg, api, streams)
}

func TestCheckReportsEachItem(t *testing.T) {
	api := &fakeAPI{
		startup: func() (map[string]jsonRaw, error) { return map[string]jsonRaw{}, nil },
		top250:  func(int, int) ([]javdb.Movie, error) { return nil, javdb.ErrAuthRequired },
	}
	streams := NewStreams([]sites.Site{
		&fakeSite{name: "jable", lookup: miss},
		&fakeSite{name: "missav", lookup: func(context.Context, string) (*sites.Result, error) { return nil, httpx.ErrBlocked }},
	}, 0)
	res := doCheckWith(context.Background(), Config{SessionToken: "stale"}, api, streams)
	text, _ := json.Marshal(res.Items)
	for _, want := range []string{"JavDB 主机与签名", "正常", "已失效", "Jable", "可访问", "MissAV", "被拦截"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("检查结果缺少 %q: %s", want, text)
		}
	}
	if !strings.Contains(res.Message, "问题") {
		t.Errorf("有异常时应提示: %q", res.Message)
	}
}

func TestCheckWithoutTokenSaysNotLoggedIn(t *testing.T) {
	api := &fakeAPI{
		startup:  func() (map[string]jsonRaw, error) { return map[string]jsonRaw{}, nil },
		rankings: func(string) ([]javdb.Movie, error) { return nil, nil },
	}
	streams := NewStreams([]sites.Site{&fakeSite{name: "jable", lookup: miss}, &fakeSite{name: "missav", lookup: miss}}, 0)
	res := doCheckWith(context.Background(), Config{}, api, streams)
	text, _ := json.Marshal(res.Items)
	if !strings.Contains(string(text), "未登录") || !strings.Contains(string(text), "日、周、月榜不受影响") {
		t.Errorf("%s", text)
	}
	if strings.Contains(res.Message, "问题") {
		t.Errorf("未登录不是故障: %q", res.Message)
	}
}

func TestCheckWithoutTokenDetectsAuthRequiredForRankings(t *testing.T) {
	api := &fakeAPI{
		startup:  func() (map[string]jsonRaw, error) { return map[string]jsonRaw{}, nil },
		rankings: func(string) ([]javdb.Movie, error) { return nil, javdb.ErrAuthRequired },
	}
	streams := NewStreams([]sites.Site{&fakeSite{name: "jable", lookup: miss}, &fakeSite{name: "missav", lookup: miss}}, 0)
	res := doCheckWith(context.Background(), Config{}, api, streams)
	text, _ := json.Marshal(res.Items)
	if !strings.Contains(string(text), "需要登录") || !strings.Contains(string(text), "登录 JavDB") {
		t.Errorf("榜单接口需要登录时应明确提示: %s", text)
	}
	if !strings.Contains(res.Message, "问题") {
		t.Errorf("榜单需要登录时应提示检查发现问题: %q", res.Message)
	}
}
