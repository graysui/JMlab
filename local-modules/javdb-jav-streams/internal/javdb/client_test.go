package javdb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"javdbjav/internal/httpx"
	"javdbjav/internal/jdsign"
)

// fakeAPI 记录请求并按路径返回预设响应。
type fakeAPI struct {
	mu       sync.Mutex
	requests []*http.Request
	forms    []string
	handler  func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeAPI) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.requests = append(f.requests, r.Clone(context.Background()))
		f.forms = append(f.forms, r.PostForm.Encode())
		f.mu.Unlock()
		f.handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// testClient 创建指向假服务的客户端，信任假服务的自签证书。
func testClient(t *testing.T, srv *httptest.Server, cfg Config) *Client {
	t.Helper()
	cfg.Host = srv.URL
	c, err := New(cfg, srvClient{srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Unix(1784134914, 0) }
	return c
}

// srvClient 把测试服务器的 *http.Client（信任其自签证书）适配成 httpx.Client。
type srvClient struct{ c *http.Client }

func (s srvClient) Do(ctx context.Context, method, rawURL string, header map[string]string, body io.Reader) (*httpx.Response, error) {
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
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &httpx.Response{Status: resp.StatusCode, Body: data, URL: rawURL, Header: resp.Header}, nil
}

func TestSignedHeadersAndPublicParams(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":1,"data":{"movies":[]}}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	if _, err := c.Rankings(context.Background(), "daily"); err != nil {
		t.Fatal(err)
	}
	r := api.requests[0]
	want := jdsign.New("", "").Sign(1784134914)
	if got := r.Header.Get("jdsignature"); got != want {
		t.Errorf("jdsignature = %q, want %q", got, want)
	}
	if r.Header.Get("user-agent") != DefaultUserAgent {
		t.Errorf("user-agent = %q", r.Header.Get("user-agent"))
	}
	if r.Header.Get("authorization") != "" {
		t.Error("未登录时不应发送 authorization")
	}
	q := r.URL.Query()
	for _, key := range []string{"app_channel", "app_version", "app_version_number", "platform", "system_version", "device_model", "device_name", "device_uuid"} {
		if q.Get(key) == "" {
			t.Errorf("缺少公共参数 %s", key)
		}
	}
	if q.Get("type") != "0" || q.Get("period") != "daily" {
		t.Errorf("榜单参数错误: %v", q)
	}
	if r.URL.Path != "/api/v1/rankings" {
		t.Errorf("路径 = %s", r.URL.Path)
	}
}

func TestBearerTokenSentWhenPresent(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":1,"data":{"movies":[]}}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{Token: "tok123"})
	if _, err := c.Top250(context.Background(), 1, 25); err != nil {
		t.Fatal(err)
	}
	if got := api.requests[0].Header.Get("authorization"); got != "Bearer tok123" {
		t.Errorf("authorization = %q", got)
	}
	q := api.requests[0].URL.Query()
	if api.requests[0].URL.Path != "/api/v1/movies/top" || q.Get("page") != "1" || q.Get("limit") != "25" || q.Get("type") != "all" {
		t.Errorf("Top250 请求错误: %s %v", api.requests[0].URL.Path, q)
	}
}

func TestAuthFailureMapsToErrAuthRequired(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":0,"action":"JWTVerificationError","message":"bad token"}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{Token: "stale"})
	_, err := c.Top250(context.Background(), 1, 25)
	if !errors.Is(err, ErrAuthRequired) {
		t.Fatalf("err = %v, want ErrAuthRequired", err)
	}
}

func TestOtherBusinessErrorIsAPIError(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":0,"action":"InvalidSignature","message":"無效的簽名"}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	_, err := c.Rankings(context.Background(), "weekly")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Action != "InvalidSignature" {
		t.Fatalf("err = %v, want APIError(InvalidSignature)", err)
	}
}

func TestSuccessAcceptsStringAndNumberForms(t *testing.T) {
	for _, success := range []string{`1`, `"1"`, `true`, `"true"`} {
		api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"success":` + success + `,"data":{"movies":[{"id":"A1","number":"ABC-123"}]}}`))
		}}
		srv := api.serve(t)
		c := testClient(t, srv, Config{})
		movies, err := c.Rankings(context.Background(), "monthly")
		if err != nil || len(movies) != 1 {
			t.Errorf("success=%s: movies=%d err=%v", success, len(movies), err)
		}
	}
}

func TestHTTPErrorStatus(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	_, err := c.Rankings(context.Background(), "daily")
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoginPostsFormAndReturnsToken(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":1,"data":{"token":"jwt-abc","user":{"id":1}}}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	token, err := c.Login(context.Background(), "alice", "s3cret")
	if err != nil || token != "jwt-abc" {
		t.Fatalf("token=%q err=%v", token, err)
	}
	r := api.requests[0]
	if r.Method != "POST" || r.URL.Path != "/api/v1/sessions" {
		t.Errorf("%s %s", r.Method, r.URL.Path)
	}
	if !strings.Contains(api.forms[0], "username=alice") || !strings.Contains(api.forms[0], "password=s3cret") {
		t.Errorf("表单缺少账号密码: %q", api.forms[0])
	}
	if strings.Contains(r.URL.RawQuery, "s3cret") {
		t.Error("密码不应出现在 URL 中")
	}
}

func TestLoginFallsBackToAccessToken(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":1,"data":{"access_token":"alt-token"}}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	if token, err := c.Login(context.Background(), "a", "b"); err != nil || token != "alt-token" {
		t.Fatalf("token=%q err=%v", token, err)
	}
}

func TestLoginWithoutTokenFails(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":1,"data":{}}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	if _, err := c.Login(context.Background(), "a", "b"); err == nil {
		t.Fatal("没有 token 应当失败")
	}
}

func TestLoginErrorDoesNotLeakPassword(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":0,"action":"LoginFailed","message":"帳號或密碼錯誤"}`))
	}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	_, err := c.Login(context.Background(), "alice", "hunter2-password")
	if err == nil || strings.Contains(err.Error(), "hunter2-password") {
		t.Fatalf("错误信息不应包含密码: %v", err)
	}
}

func TestDetailRejectsUnsafeID(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	for _, id := range []string{"", "a/b", "a?b", "a#b", `a\b`} {
		if _, err := c.Detail(context.Background(), id); err == nil {
			t.Errorf("id %q 应被拒绝", id)
		}
	}
	if len(api.requests) != 0 {
		t.Error("非法 ID 不应发出请求")
	}
}

func TestRankingsRejectsUnknownPeriod(t *testing.T) {
	api := &fakeAPI{handler: func(w http.ResponseWriter, r *http.Request) {}}
	srv := api.serve(t)
	c := testClient(t, srv, Config{})
	if _, err := c.Rankings(context.Background(), "yearly"); err == nil {
		t.Fatal("未知周期应被拒绝")
	}
}

func TestMovieAccessorsAreTolerant(t *testing.T) {
	m := Movie{"id": "A1", "number": float64(123), "score": "4.5", "tags": []any{map[string]any{"name": "x"}, "bad", float64(3)}}
	if m.Str("number") != "123" {
		t.Errorf("Str(number) = %q", m.Str("number"))
	}
	if f, ok := m.Float("score"); !ok || f != 4.5 {
		t.Errorf("Float(score) = %v %v", f, ok)
	}
	if objs := m.Objects("tags"); len(objs) != 1 {
		t.Errorf("Objects(tags) = %d, want 1", len(objs))
	}
	if m.Str("missing") != "" {
		t.Error("缺失字段应返回空串")
	}
}
