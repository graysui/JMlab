package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"javsites/modules/olevod/internal/olevod"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
)

func fixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
	mux.HandleFunc("/v1/pub/index/data", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"image_base":"https://img.example.test"}}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/type", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":[{"typeId":1,"typeName":"电影"}]}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/true/3/0/0/1/0/0/hot/1/48", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"total":1,"list":[{"id":1001,"typeId1":1,"name":"测试影片","picThumb":"upload/poster.jpg","year":"2020","score":8.5}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/true/3/0/0/1/0/0/hot/1/4", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"total":1,"list":[{"id":1001,"typeId1":1,"name":"测试影片","picThumb":"upload/poster.jpg","year":"2020","score":8.5}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/true/3/0/0/1/0/0/hot/2/48", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"total":2,"list":[{"id":1003,"typeId1":1,"name":"第二页影片","year":"2021"}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/list/true/3/0/0/1/0/0/update/1/48", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"total":1,"list":[{"id":1001,"typeId1":1,"name":"测试影片","picThumb":"upload/poster.jpg","year":"2020","score":8.5}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/detail/1001/true", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{
			"id":1001,"typeId":101,"typeId1":1,"name":"测试影片","pic":"upload/poster.jpg","picThumb":"upload/poster.jpg",
			"content":"<p>剧情 &amp; 介绍</p>","actor":"演员甲 / 演员乙","director":"导演丙","score":8.5,"year":"2020","area":"大陆","lang":"国语","remarks":"高清",
			"urls":[
				{"index":"1","title":"高清播放","url":"https://127.0.0.1:1/hls/one.m3u8","vip":"False","new":"False"},
				{"index":"2","title":"备用","url":"https://127.0.0.1:1/hls/two.m3u8","vip":"False"}
			]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/detail/1002/true", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"id":1002,"name":"VIP 影片","vip":true,
			"urls":[{"index":"1","title":"高清","url":"","vip":"True"}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/detail/1003/true", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":0,"data":{"id":1003,"name":"HTTP 来源","typeId1":1,
			"urls":[{"index":"1","title":"高清","url":"http://cdn.example.test/a.m3u8","vip":false}]}}`)
	})
	mux.HandleFunc("/v1/pub/vod/detail/7/true", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":12,"msg":"private-token-echo","data":null}`)
	})
	mux.HandleFunc("/media.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n"))
	})
	mux.HandleFunc("/bad.m3u8", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>blocked</html>"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/pub/index/search/") {
			writeJSON(w, `{"code":0,"data":{"total":1,"data":[{"type":"vod","list":[{"id":1003,"typeId1":1,"name":"搜索结果","year":"2021"}]}]}}`)
			return
		}
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newTestRuntime(t *testing.T) (*Runtime, *httptest.Server) {
	t.Helper()
	srv := fixtureServer(t)
	hc, err := httpx.New(httpx.Options{AllowHTTP: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{StreamTTL: 2 * time.Hour}
	rt := NewRuntime(cfg, olevod.NewClient(hc, srv.URL), nil)
	return rt, srv
}

func businessError(t *testing.T, err error) *jmlab.BusinessError {
	t.Helper()
	var be *jmlab.BusinessError
	if !errors.As(err, &be) {
		t.Fatalf("expected BusinessError, got %v", err)
	}
	if be.Status == 401 || be.Status == 403 || be.Status >= 500 || be.Status < 400 {
		t.Fatalf("business error status must be non-auth 4xx, got %d", be.Status)
	}
	return be
}

func TestParseConfigClampsStreamTTL(t *testing.T) {
	cfg := ParseConfig(map[string]any{"upstreamProxy": " socks5://127.0.0.1:1080 ", "streamTtlMinutes": 0.1})
	if cfg.StreamTTL != time.Minute || cfg.Proxy != "socks5://127.0.0.1:1080" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	cfg = ParseConfig(map[string]any{"streamTtlMinutes": 100000})
	if cfg.StreamTTL != 24*time.Hour {
		t.Fatalf("ttl should clamp to 24h: %v", cfg.StreamTTL)
	}
}

func TestFactoryBuildsConfiguredRuntime(t *testing.T) {
	fp, rt, err := Factory(map[string]any{"streamTtlMinutes": 30}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if fp == "" || len(rt.Capabilities().AvailableRankingTypes) != 8 {
		t.Fatalf("unexpected factory result: fp=%q caps=%+v", fp, rt.Capabilities())
	}
	if _, _, err := Factory(map[string]any{"upstreamProxy": "://bad"}, nil, nil); err == nil {
		t.Fatal("invalid proxy should fail factory configuration")
	}
}

func TestCapabilitiesAndRankings(t *testing.T) {
	rt, _ := newTestRuntime(t)
	caps := rt.Capabilities()
	if len(caps.AvailableRankingTypes) != 8 || !caps.SupportsSearch || !caps.SupportsRankings || !caps.SupportsStreams {
		t.Fatalf("unexpected caps: %+v", caps)
	}
	resp, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "movie-hot", Period: "all", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 1 || resp.Items[0].Rank != 1 || resp.Items[0].Title != "测试影片" {
		t.Fatalf("unexpected ranking: %+v", resp)
	}
	if resp.Items[0].PosterURL != "https://img.example.test/upload/poster.jpg" {
		t.Fatalf("unexpected poster: %s", resp.Items[0].PosterURL)
	}
	if resp.Items[0].ProviderIDs[siteName] != "1001" || !strings.Contains(resp.Items[0].SourceURL, "/details-1-1001.html") {
		t.Fatalf("unexpected summary identity: %+v", resp.Items[0])
	}
	second, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "movie-hot", Period: "all", Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 || second.Items[0].Rank != 2 || second.Items[0].Title != "第二页影片" {
		t.Fatalf("second page rank should continue after previous page count: %+v", second)
	}
	empty, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "movie-hot", Period: "all", Page: 3})
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("page beyond max should be empty without error: %+v err=%v", empty, err)
	}
	_, err = rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "nope"})
	if be := businessError(t, err); !strings.Contains(be.Message, "榜单") {
		t.Fatalf("unexpected message: %s", be.Message)
	}
}

func TestSearch(t *testing.T) {
	rt, _ := newTestRuntime(t)
	ctx := context.Background()
	resp, err := rt.Search(ctx, jmlab.SearchRequest{Query: "测试", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 1 || resp.Total != 1 || resp.Items[0].Title != "搜索结果" {
		t.Fatalf("unexpected search: %+v", resp)
	}
	empty, err := rt.Search(ctx, jmlab.SearchRequest{Query: "  "})
	if err != nil || len(empty.Items) != 0 || empty.Total != 0 {
		t.Fatalf("empty query should return empty result: %+v err=%v", empty, err)
	}
	other, err := rt.Search(ctx, jmlab.SearchRequest{Query: "测试", ItemType: "series"})
	if err != nil || len(other.Items) != 0 {
		t.Fatalf("non-movie search should be empty: %+v err=%v", other, err)
	}
}

func TestDetailDiscoverResolve(t *testing.T) {
	rt, _ := newTestRuntime(t)
	ctx := context.Background()

	detail, err := rt.Detail(ctx, jmlab.DetailRequest{SourceID: "1001"})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "测试影片" || detail.Overview != "剧情 & 介绍" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if detail.ProductionYear == nil || *detail.ProductionYear != 2020 {
		t.Fatalf("expected year 2020: %+v", detail.ProductionYear)
	}
	if detail.Rating == nil || *detail.Rating != 8.5 {
		t.Fatalf("expected rating 8.5: %+v", detail.Rating)
	}
	roles := map[string]string{}
	for _, e := range detail.Entities {
		roles[e.Name] = e.Role
	}
	if roles["演员甲"] != "actor" || roles["演员乙"] != "actor" || roles["导演丙"] != "director" {
		t.Fatalf("unexpected entities: %+v", detail.Entities)
	}
	if len(detail.Images) != 1 || detail.Images[0].URL != "https://img.example.test/upload/poster.jpg" {
		t.Fatalf("unexpected images: %+v", detail.Images)
	}

	disc, err := rt.Discover(ctx, jmlab.DiscoverRequest{ProviderIDs: map[string]string{siteName: "1001"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(disc.Candidates) != 2 {
		t.Fatalf("expected 2 episode candidates, got %d", len(disc.Candidates))
	}
	first := disc.Candidates[0]
	if first.CandidateID != "olevod:1001:ep:1" || first.Protocol != "hls" || first.IsPreview {
		t.Fatalf("unexpected candidate: %+v", first)
	}
	if first.Label != "第1集 · 高清播放" || disc.Candidates[1].Label != "第2集 · 备用" {
		t.Fatalf("unexpected labels: %+v", disc.Candidates)
	}
	res, err := rt.Resolve(ctx, jmlab.ResolveRequest{CandidateID: first.CandidateID, EncryptedPayload: first.EncryptedPayload})
	if err != nil {
		t.Fatal(err)
	}
	if res.StreamURL != "https://127.0.0.1:1/hls/one.m3u8" || res.Protocol != "hls" {
		t.Fatalf("unexpected resolve: %+v", res)
	}
	if res.DirectPlay != true || res.RequiresProxy != false || res.ExpiresAt == "" {
		t.Fatalf("expected direct play with expiry: %+v", res)
	}
	if res.RequiredHeaders["User-Agent"] != olevod.UserAgent || res.RequiredHeaders["Referer"] != "https://www.olevod.com/" {
		t.Fatalf("missing direct play headers: %+v", res.RequiredHeaders)
	}

	hm, err := rt.Discover(ctx, jmlab.DiscoverRequest{ProviderIDs: map[string]string{siteName: "1003"}})
	if err != nil || len(hm.Candidates) != 1 {
		t.Fatalf("unexpected http source candidates: %+v err=%v", hm, err)
	}
	upgraded, err := rt.Resolve(ctx, jmlab.ResolveRequest{CandidateID: hm.Candidates[0].CandidateID, EncryptedPayload: hm.Candidates[0].EncryptedPayload})
	if err != nil || upgraded.StreamURL != "https://cdn.example.test/a.m3u8" {
		t.Fatalf("http stream should be upgraded to https: %+v err=%v", upgraded, err)
	}
}

func TestBusinessErrorsAndFallback(t *testing.T) {
	rt, _ := newTestRuntime(t)
	ctx := context.Background()

	if _, err := rt.Detail(ctx, jmlab.DetailRequest{SourceID: "abc"}); !errors.Is(err, jmlab.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for invalid id, got %v", err)
	}
	_, err := rt.Detail(ctx, jmlab.DetailRequest{SourceID: "7"})
	be := businessError(t, err)
	if strings.Contains(be.Message, "private-token-echo") || !strings.Contains(be.Message, "登录") {
		t.Fatalf("unexpected login business error: %s", be.Message)
	}
	_, err = rt.Discover(ctx, jmlab.DiscoverRequest{ProviderIDs: map[string]string{siteName: "1002"}})
	if be := businessError(t, err); !strings.Contains(be.Message, "VIP") {
		t.Fatalf("vip should return readable business error: %s", be.Message)
	}
	_, err = rt.Resolve(ctx, jmlab.ResolveRequest{EncryptedPayload: "not-json"})
	businessError(t, err)
	probe, err := rt.Probe(ctx, jmlab.ProbeRequest{EncryptedPayload: "not-json"})
	if err != nil || probe.Healthy || probe.Error == "" {
		t.Fatalf("invalid payload probe should be unhealthy: %+v err=%v", probe, err)
	}

	rt.putSummary(jmlab.MediaSummary{
		SourceID:    "1009",
		Title:       "兜底影片",
		ItemType:    "movie",
		PosterURL:   "https://img.example.test/p.jpg",
		ProviderIDs: map[string]string{siteName: "1009"},
	})
	fallback, err := rt.Detail(ctx, jmlab.DetailRequest{SourceID: "1009"})
	if err != nil || fallback.Title != "兜底影片" || fallback.SourceID != "1009" || len(fallback.Images) != 1 {
		t.Fatalf("expected summary fallback detail: %+v err=%v", fallback, err)
	}
}

func TestProbeAndAction(t *testing.T) {
	rt, srv := newTestRuntime(t)
	ctx := context.Background()

	hc, err := httpx.New(httpx.Options{AllowHTTP: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	client := olevod.NewClient(hc, srv.URL)
	if healthy, status, msg := client.ProbeStream(ctx, srv.URL+"/media.m3u8", olevod.StreamHeaders()); !healthy || status != 200 || msg != "" {
		t.Fatalf("expected healthy HLS fixture: healthy=%v status=%d msg=%s", healthy, status, msg)
	}
	if healthy, _, _ := client.ProbeStream(ctx, srv.URL+"/bad.m3u8", olevod.StreamHeaders()); healthy {
		t.Fatal("non-HLS body must not be considered healthy")
	}

	// 详情里的媒体地址指向不可达回环端口，预期检查动作返回部分异常而不报错。
	check, err := rt.Action(ctx, "check", jmlab.ActionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Items) < 3 || check.Message == "" {
		t.Fatalf("unexpected check result: %+v", check)
	}
	if check.Values["status"] != "部分异常" {
		t.Fatalf("expected partial failure from unreachable stream, got %+v", check.Values)
	}
	logs, err := rt.Action(ctx, "logs", jmlab.ActionRequest{})
	if err != nil || logs.Message == "" {
		t.Fatalf("unexpected logs result: %+v err=%v", logs, err)
	}
	if _, err := rt.Action(ctx, "nope", jmlab.ActionRequest{}); !errors.Is(err, jmlab.ErrNotFound) {
		t.Fatalf("unknown action should return ErrNotFound, got %v", err)
	}

	// 候选载荷只保存稳定引用，不包含真实流地址。
	disc, err := rt.Discover(ctx, jmlab.DiscoverRequest{ProviderIDs: map[string]string{siteName: "1001"}})
	if err != nil {
		t.Fatal(err)
	}
	var p streamPayload
	if err := json.Unmarshal([]byte(disc.Candidates[0].EncryptedPayload), &p); err != nil {
		t.Fatal(err)
	}
	if p.ID != 1001 || p.Index != 1 || p.Site != siteName {
		t.Fatalf("unexpected payload: %+v", p)
	}
	if strings.Contains(disc.Candidates[0].EncryptedPayload, "127.0.0.1") {
		t.Fatalf("payload must not contain stream URL: %s", disc.Candidates[0].EncryptedPayload)
	}
}
