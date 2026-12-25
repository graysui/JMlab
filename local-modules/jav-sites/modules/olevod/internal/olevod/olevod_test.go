package olevod

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"javsites/pkg/httpx"
)

func TestSignatureMatchesReferenceVectors(t *testing.T) {
	cases := []struct {
		seconds int64
		want    string
	}{
		{1700000000, "249000ecf8310060b801007a28e300c1"},
		{1788825600, "a3c0e0eb4e210ca3366114456593081d"},
	}
	for _, c := range cases {
		if got := SignatureAt(c.seconds); got != c.want {
			t.Fatalf("SignatureAt(%d) = %s, want %s", c.seconds, got, c.want)
		}
	}
}

type fixture struct {
	server *httptest.Server
	client *Client

	mu       sync.Mutex
	rawPaths []string
	queries  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
	mux.HandleFunc("/v1/pub/index/data", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"image_base":"https://img.example.test"}}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/type", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":[{"typeId":1,"typeName":"电影","area":["美国"],"year":["2025"],"children":[]}]}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/true/3/0/0/1/0/0/hot/1/4", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"list":[{"id":49309,"name":"孤注一掷","picThumb":"upload/poster.jpg","typeId1":1,"year":"2023","vip":false}],"total":1}}`)
	})
	mux.HandleFunc("/v1/pub/vod/detail/49309/true", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"id":49309,"name":"孤注一掷","pic":"upload/poster.jpg","typeId1":1,"year":"2023","score":8,"vip":false,
			"urls":[{"index":"1","title":"高清播放","url":"https://cdn.example.test/one.m3u8","vip":"False","new":"False"}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/detail/404/true", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":13,"msg":"private-token-echo","data":null}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/pub/index/search/") {
			writeJSON(w, `{"code":0,"data":{"total":3,"data":[{"type":"vod","list":[{"id":49309,"name":"搜索结果","typeId1":1,"year":"2023"}]}]}}`)
			return
		}
		http.NotFound(w, r)
	})
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.rawPaths = append(f.rawPaths, r.URL.EscapedPath())
		f.queries = append(f.queries, r.URL.RawQuery)
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.server.Close)

	hc, err := httpx.New(httpx.Options{AllowHTTP: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	f.client = NewClient(hc, f.server.URL)
	f.client.SetClock(func() time.Time { return time.Unix(1700000000, 0) })
	return f
}

func TestImageBaseBrowseAndDetail(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	if got := f.client.Image(ctx, "upload/a.jpg"); got != "https://img.example.test/upload/a.jpg" {
		t.Fatalf("unexpected image URL: %s", got)
	}
	if got := f.client.Image(ctx, "http://cdn.example.test/x.jpg"); got != "https://cdn.example.test/x.jpg" {
		t.Fatalf("http image should be upgraded to https: %s", got)
	}

	cats, err := f.client.Categories(ctx)
	if err != nil || len(cats) != 1 || cats[0].TypeName != "电影" {
		t.Fatalf("unexpected categories: %+v, err=%v", cats, err)
	}

	browse, err := f.client.Browse(ctx, Filter{Category: 1, Membership: 3, Sort: "hot"}, 1, 4)
	if err != nil || len(browse.Items) != 1 || int64(browse.Items[0].ID) != 49309 {
		t.Fatalf("unexpected browse: %+v, err=%v", browse, err)
	}

	detail, err := f.client.Detail(ctx, 49309)
	if err != nil || len(detail.URLs) != 1 || detail.URLs[0].URL != "https://cdn.example.test/one.m3u8" {
		t.Fatalf("unexpected detail: %+v, err=%v", detail, err)
	}
	if detail.URLs[0].Index != 1 || bool(detail.URLs[0].Vip) {
		t.Fatalf("expected flex string index/vip parsed: %+v", detail.URLs[0])
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		t.Fatal("expected upstream requests")
	}
	for _, q := range f.queries {
		if !strings.Contains(q, "_vv=") {
			t.Fatalf("request missing _vv signature: %q", q)
		}
	}
	if !strings.Contains(f.queries[0], "249000ecf8310060b801007a28e300c1") {
		t.Fatalf("expected reference signature for fixed clock, got %q", f.queries[0])
	}
}

func TestSearchEscapesSlashAndParsesGroup(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	res, err := f.client.Search(ctx, "A/B ? 电影", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Total != 3 || res.Items[0].Name != "搜索结果" {
		t.Fatalf("unexpected search result: %+v", res)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.rawPaths) != 1 {
		t.Fatalf("expected one search request, got %d", len(f.rawPaths))
	}
	if !strings.Contains(f.rawPaths[0], "/search/A%2FB%20%3F%20%E7%94%B5%E5%BD%B1/vod/0/1/20") {
		t.Fatalf("search term not kept as one path segment: %s", f.rawPaths[0])
	}
}

func TestAPIErrorDoesNotEchoServerMessage(t *testing.T) {
	f := newFixture(t)
	_, err := f.client.Detail(context.Background(), 404)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 13 {
		t.Fatalf("expected APIError code 13, got %v", err)
	}
	if strings.Contains(err.Error(), "private-token-echo") {
		t.Fatalf("error must not echo upstream message: %v", err)
	}
	if got := NormalizeStreamURL("http://cdn.example.test/a.m3u8"); got != "https://cdn.example.test/a.m3u8" {
		t.Fatalf("unexpected normalized URL: %s", got)
	}
}
