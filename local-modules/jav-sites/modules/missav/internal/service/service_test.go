package service

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"javsites/modules/missav/internal/missav"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
	"javsites/pkg/mirrors"
)

type stubWeb struct {
	mu    sync.Mutex
	pages map[string]*httpx.Response
	delay map[string]time.Duration
	calls []string
}

func (s *stubWeb) Do(ctx context.Context, _ string, rawURL string, _ map[string]string, _ io.Reader) (*httpx.Response, error) {
	s.mu.Lock()
	s.calls = append(s.calls, rawURL)
	d := s.delay[rawURL]
	r := s.pages[rawURL]
	s.mu.Unlock()

	if d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r != nil {
		return r, nil
	}
	return &httpx.Response{Status: 404, Body: []byte("not found"), URL: rawURL}, nil
}

func (s *stubWeb) callsFor(substr string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if strings.Contains(c, substr) {
			n++
		}
	}
	return n
}

func pageHTML(body string) *httpx.Response {
	return &httpx.Response{Status: 200, Body: []byte(body)}
}

const (
	listPage1 = `<html><body>
<div class="thumbnail"><a href="https://missav.ai/cn/abc-001-chinese-subtitle"><img data-src="https://fourhoi.com/abc-001/cover-t.jpg"></a><a class="text-secondary" href="https://missav.ai/cn/abc-001-chinese-subtitle">ABC-001 第一部</a></div>
<div class="thumbnail"><a href="https://missav.ai/cn/abc-002"><img data-src="https://fourhoi.com/abc-002/cover-t.jpg"></a><a class="text-secondary" href="https://missav.ai/cn/abc-002">ABC-002 第二部</a></div>
<a href="/cn/today-hot?page=2">2</a>
</body></html>`
	listPage2 = `<html><body>
<div class="thumbnail"><a href="https://missav.ai/cn/abc-003"><img data-src="https://fourhoi.com/abc-003/cover-t.jpg"></a><a class="text-secondary" href="https://missav.ai/cn/abc-003">ABC-003 第三部</a></div>
</body></html>`
	detailABC001 = `<html><head>
<meta property="og:title" content="ABC-001 第一部">
<meta property="og:description" content="简介1">
<meta property="og:image" content="https://fourhoi.com/abc-001/cover-n.jpg">
<meta property="og:video:duration" content="5400">
</head><body><h1>ABC-001 第一部</h1>
<script>eval(function(p,a,c,k,e,d){return p}('0 1=\'2://3.4/5/6/7.8\';0 9=\'2://3.4/5/a/7.8\';',11,11,'var|s720|https|surrit|com|u1|720p|video|m3u8|s1080|1080p'.split('|')))</script>
</body></html>`
)

func TestRankingsPaginationDetailFallbackAndZeroExtraDiscover(t *testing.T) {
	web := &stubWeb{pages: map[string]*httpx.Response{
		"https://missav.ai/cn/today-hot":                  pageHTML(listPage1),
		"https://missav.ai/cn/today-hot?page=2":           pageHTML(listPage2),
		"https://missav.ai/cn/abc-001-chinese-subtitle":   pageHTML(detailABC001),
		"https://missav.ai/cn/abc-002":                    {Status: 500, Body: []byte("err")},
		"https://surrit.com/u1/1080p/video.m3u8":          {Status: 200, Body: []byte("#EXTM3U\n#EXTINF:10,\n0.ts\n")},
	}}
	rt := NewRuntime(Config{Mirrors: []string{"missav.ai"}, StreamTTL: 60 * time.Minute}, missav.NewClient(web, mirrors.New([]string{"missav.ai"}, nil)), nil)
	defer rt.Close()

	// 1. 榜单第 1 页与第 2 页 rank 连续不重复
	p1, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "today-hot", Period: "all", Page: 1})
	if err != nil || len(p1.Items) != 2 || p1.Items[0].Rank != 1 || p1.Items[1].Rank != 2 {
		t.Fatalf("page1 异常: res=%+v err=%v", p1, err)
	}
	p2, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "today-hot", Period: "all", Page: 2})
	if err != nil || len(p2.Items) != 1 || p2.Items[0].Rank != 3 {
		t.Fatalf("page2 rank 应顺延为 3: res=%+v err=%v", p2, err)
	}

	// 2. 详情正常获取并预缓存流
	d1, err := rt.Detail(context.Background(), jmlab.DetailRequest{SourceID: "abc-001-chinese-subtitle"})
	if err != nil || d1.SourceID != "abc-001-chinese-subtitle" || d1.ProviderIDs["missav"] != "abc-001-chinese-subtitle" {
		t.Fatalf("detail1 异常: %+v err=%v", d1, err)
	}

	// 3. 详情 500 时回退榜单摘要，不中断榜单任务
	d2, err := rt.Detail(context.Background(), jmlab.DetailRequest{SourceID: "abc-002"})
	if err != nil || d2.SourceID != "abc-002" || d2.Title != "ABC-002 第二部" {
		t.Fatalf("detail2 应使用摘要兜底: %+v err=%v", d2, err)
	}

	// 4. discover 命中 detail 预缓存，仅返回最高 1080p 单一候选
	before := web.callsFor("abc-001-chinese-subtitle")
	disc, err := rt.Discover(context.Background(), jmlab.DiscoverRequest{
		ItemID:      "item_1",
		Title:       "ABC-001",
		ProviderIDs: map[string]string{"missav": "abc-001-chinese-subtitle", "code": "ABC-001"},
	})
	if err != nil || disc.Pending || len(disc.Candidates) != 1 {
		t.Fatalf("discover 应命中单候选: %+v err=%v", disc, err)
	}
	if after := web.callsFor("abc-001-chinese-subtitle"); after != before {
		t.Fatalf("discover 命中预缓存不应再次请求详情页: before=%d after=%d", before, after)
	}
	cand := disc.Candidates[0]
	if cand.Quality != "1080p" || !strings.Contains(cand.Label, "1080P") || !strings.Contains(cand.Label, "中字") {
		t.Fatalf("候选标签或画质不符: %+v", cand)
	}
	if strings.Contains(cand.EncryptedPayload, "surrit.com") || strings.Contains(cand.EncryptedPayload, ".m3u8") {
		t.Fatalf("encryptedPayload 不得包含流地址: %s", cand.EncryptedPayload)
	}

	// 5. 非本模块作品（无 providerIds.missav）直接返回空，不发搜索请求
	beforeSearch := web.callsFor("/search/")
	other, err := rt.Discover(context.Background(), jmlab.DiscoverRequest{
		ItemID:      "item_other",
		Title:       "ABC-001",
		ProviderIDs: map[string]string{"code": "ABC-001"},
	})
	if err != nil || other.Pending || len(other.Candidates) != 0 || web.callsFor("/search/") != beforeSearch {
		t.Fatalf("非本模块作品应跳过且不发搜索请求: res=%+v err=%v", other, err)
	}

	// 6. resolve 返回最高清晰度流、requiredHeaders 与 expiresAt
	resolved, err := rt.Resolve(context.Background(), jmlab.ResolveRequest{
		CandidateID:      cand.CandidateID,
		EncryptedPayload: cand.EncryptedPayload,
	})
	if err != nil || resolved.StreamURL != "https://surrit.com/u1/1080p/video.m3u8" || resolved.Protocol != "hls" || resolved.RequiresProxy || !resolved.DirectPlay {
		t.Fatalf("resolve 异常: %+v err=%v", resolved, err)
	}
	if resolved.RequiredHeaders["User-Agent"] != httpx.ChromeUA || resolved.RequiredHeaders["Referer"] != "https://missav.ai/" {
		t.Fatalf("requiredHeaders 缺失: %+v", resolved.RequiredHeaders)
	}

	// 7. probe 探测健康
	probe, err := rt.Probe(context.Background(), jmlab.ProbeRequest{
		CandidateID:      cand.CandidateID,
		EncryptedPayload: cand.EncryptedPayload,
	})
	if err != nil || !probe.Healthy || probe.StatusCode != 200 {
		t.Fatalf("probe 应健康: %+v err=%v", probe, err)
	}
}

func TestDiscoverSlowReturnsPendingThenCompletes(t *testing.T) {
	web := &stubWeb{
		pages: map[string]*httpx.Response{
			"https://missav.ai/cn/slow-001": pageHTML(detailABC001),
		},
		delay: map[string]time.Duration{
			"https://missav.ai/cn/slow-001": 2100 * time.Millisecond,
		},
	}
	rt := NewRuntime(Config{Mirrors: []string{"missav.ai"}}, missav.NewClient(web, mirrors.New([]string{"missav.ai"}, nil)), nil)
	defer rt.Close()

	disc1, err := rt.Discover(context.Background(), jmlab.DiscoverRequest{
		ProviderIDs: map[string]string{"missav": "slow-001"},
	})
	if err != nil || !disc1.Pending || len(disc1.Candidates) != 0 {
		t.Fatalf("超过 1.8s 应返回 pending: %+v err=%v", disc1, err)
	}

	time.Sleep(500 * time.Millisecond)
	disc2, err := rt.Discover(context.Background(), jmlab.DiscoverRequest{
		ProviderIDs: map[string]string{"missav": "slow-001"},
	})
	if err != nil || disc2.Pending || len(disc2.Candidates) != 1 {
		t.Fatalf("后台完成后再次 discover 应直接命中: %+v err=%v", disc2, err)
	}
}

func TestCheckActionHealthyAndBlocked(t *testing.T) {
	webOK := &stubWeb{pages: map[string]*httpx.Response{
		"https://missav.ai/cn/today-hot":                pageHTML(listPage1),
		"https://missav.ai/cn/abc-001-chinese-subtitle": pageHTML(detailABC001),
	}}
	rtOK := NewRuntime(Config{Mirrors: []string{"missav.ai"}}, missav.NewClient(webOK, mirrors.New([]string{"missav.ai"}, nil)), nil)
	defer rtOK.Close()

	resOK, err := rtOK.Action(context.Background(), "check", jmlab.ActionRequest{})
	if err != nil || resOK.Values["status"] != "正常" || len(resOK.Items) < 2 {
		t.Fatalf("check 正常场景异常: %+v err=%v", resOK, err)
	}

	webBlocked := &stubWeb{pages: map[string]*httpx.Response{
		"https://missav.ai/cn/today-hot": {Status: 403, Body: []byte("Just a moment...")},
	}}
	rtBlocked := NewRuntime(Config{Mirrors: []string{"missav.ai"}}, missav.NewClient(webBlocked, mirrors.New([]string{"missav.ai"}, nil)), nil)
	defer rtBlocked.Close()

	resBlocked, err := rtBlocked.Action(context.Background(), "check", jmlab.ActionRequest{})
	if err != nil || resBlocked.Values["status"] != "受阻/冷却" {
		t.Fatalf("check 受阻应返回 200 ActionResult 诊断: %+v err=%v", resBlocked, err)
	}
	raw, _ := json.Marshal(resBlocked)
	if !strings.Contains(string(raw), "冷却") {
		t.Fatalf("check 受阻文案不清晰: %s", raw)
	}
}
