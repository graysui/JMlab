package service

import (
	"context"
	"io"
	"strings"
	"testing"

	"javsites/modules/jable/internal/jable"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
	"javsites/pkg/mirrors"
)

type stubWeb struct {
	pages map[string]*httpx.Response
}

func (s *stubWeb) Do(_ context.Context, _ string, rawURL string, _ map[string]string, _ io.Reader) (*httpx.Response, error) {
	if r := s.pages[rawURL]; r != nil {
		return r, nil
	}
	return &httpx.Response{Status: 404, Body: []byte("not found"), URL: rawURL}, nil
}

const (
	listPage = `<html><body>
<div class="video-img-box"><div class="img-box"><a href="https://jable.tv/videos/abc-123/"><img class="lazyload" data-src="https://assets.example.com/1.jpg"><span class="label">1:30:00</span></a></div>
<div class="detail"><h6 class="title"><a href="https://jable.tv/videos/abc-123/">ABC-123 示例标题</a></h6></div></div>
</body></html>`
	detailPage = `<html><head>
<meta property="og:title" content="ABC-123 示例标题">
<meta property="og:image" content="https://assets.example.com/preview.jpg">
</head><body>
<script>var hlsUrl = 'https://cdn.example.com/stream/abc-123/video.m3u8?token=fixture';</script>
<a href="https://jable.tv/categories/chinese-subtitle/" class="cat">中文字幕</a>
</body></html>`
)

func newTestRuntime() *Runtime {
	web := &stubWeb{pages: map[string]*httpx.Response{
		"https://jable.tv/hot/":            {Status: 200, Body: []byte(listPage)},
		"https://jable.tv/videos/abc-123/": {Status: 200, Body: []byte(detailPage)},
	}}
	client := jable.NewClient(web, mirrors.New([]string{"jable.tv"}, jable.DefaultMirrors))
	return NewRuntime(ParseConfig(nil), client, nil)
}

func TestRankingsDetailDiscoverResolveDirect(t *testing.T) {
	rt := newTestRuntime()
	defer rt.Close()
	ctx := context.Background()

	rank, err := rt.Rankings(ctx, jmlab.RankingsRequest{RankingType: "hot", Period: "all", Page: 1})
	if err != nil || len(rank.Items) != 1 || rank.Items[0].SourceID != "abc-123" {
		t.Fatalf("rankings = %+v, %v", rank, err)
	}
	detail, err := rt.Detail(ctx, jmlab.DetailRequest{SourceID: "abc-123"})
	if err != nil || detail.ProviderIDs["jable"] != "abc-123" {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	disc, err := rt.Discover(ctx, jmlab.DiscoverRequest{ProviderIDs: map[string]string{"jable": "abc-123"}})
	if err != nil || len(disc.Candidates) != 1 {
		t.Fatalf("discover = %+v, %v", disc, err)
	}
	res, err := rt.Resolve(ctx, jmlab.ResolveRequest{
		CandidateID:      disc.Candidates[0].CandidateID,
		EncryptedPayload: disc.Candidates[0].EncryptedPayload,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.DirectPlay || res.RequiresProxy {
		t.Fatalf("directPlay=%v requiresProxy=%v, want true/false", res.DirectPlay, res.RequiresProxy)
	}
	if !strings.HasPrefix(res.StreamURL, "https://cdn.example.com/") {
		t.Fatalf("stream = %q", res.StreamURL)
	}
	if res.RequiredHeaders["Referer"] == "" || res.RequiredHeaders["User-Agent"] == "" {
		t.Fatalf("headers = %v", res.RequiredHeaders)
	}
}

func TestCheckAction(t *testing.T) {
	rt := newTestRuntime()
	defer rt.Close()
	res, err := rt.Action(context.Background(), "check", jmlab.ActionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Values["status"] != "正常" {
		t.Fatalf("check = %+v", res)
	}
}

func TestDiscoverIgnoresOtherModules(t *testing.T) {
	rt := newTestRuntime()
	defer rt.Close()
	disc, err := rt.Discover(context.Background(), jmlab.DiscoverRequest{ProviderIDs: map[string]string{"missav": "abc-123"}})
	if err != nil || len(disc.Candidates) != 0 {
		t.Fatalf("discover = %+v, %v", disc, err)
	}
}
