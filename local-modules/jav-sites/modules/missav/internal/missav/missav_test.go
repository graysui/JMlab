package missav

import (
	"context"
	"errors"
	"io"
	"testing"

	"javsites/pkg/httpx"
	"javsites/pkg/mirrors"
)

type fakeHTTP struct {
	pages map[string]*httpx.Response
	calls []string
}

func (f *fakeHTTP) Do(_ context.Context, _ string, rawURL string, _ map[string]string, _ io.Reader) (*httpx.Response, error) {
	f.calls = append(f.calls, rawURL)
	if r, ok := f.pages[rawURL]; ok {
		return r, nil
	}
	return &httpx.Response{Status: 404, Body: []byte("not found"), URL: rawURL}, nil
}

const sampleListingHTML = `<html><body>
<div class="thumbnail">
  <a href="https://missav.ai/cn/ssis-123-chinese-subtitle">
    <img data-src="https://fourhoi.com/ssis-123-chinese-subtitle/cover-t.jpg" alt="SSIS-123 封面">
  </a>
  <span class="badge">中文字幕</span>
  <span style="display:none">无码流出</span>
  <span hidden>英文字幕</span>
  <span>02:05:10</span>
  <a class="text-secondary" href="https://missav.ai/cn/ssis-123-chinese-subtitle">SSIS-123 精选作品</a>
</div>
<div class="thumbnail">
  <a href="https://missav.ai/cn/fc2-ppv-4567890">
    <img src="https://fourhoi.com/fc2-ppv-4567890/cover-t.jpg" alt="FC2">
  </a>
  <span>01:10:00</span>
  <a class="text-secondary" href="https://missav.ai/cn/fc2-ppv-4567890">FC2-PPV-4567890 素人实录</a>
</div>
<div class="thumbnail">
  <a class="text-secondary" href="https://missav.ai/cn/genres/single">分类不应入列</a>
</div>
<nav><a href="/cn/today-hot?page=2">2</a><a href="/cn/today-hot?page=5">5</a></nav>
</body></html>`

const sampleDetailDirectVariantsHTML = `<html><head>
<meta property="og:title" content="OG 标题">
<meta property="og:description" content="一部测试简介">
<meta property="og:image" content="https://fourhoi.com/ssis-123-chinese-subtitle/cover-n.jpg">
<meta property="og:video:duration" content="7510">
</head><body>
<h1>SSIS-123 精选作品</h1>
<time datetime="2026-11-01T00:00:00Z">2026-11-01</time>
<div class="space-y-2">
  <a href="https://missav.ai/cn/actresses/actor-a">演员甲</a>
  <a href="https://missav.ai/cn/genres/drama">剧情</a>
  <a href="https://missav.ai/cn/makers/s1">S1</a>
  <a href="https://missav.ai/cn/directors/dir-1">导演乙</a>
  <a href="https://missav.ai/cn/chinese-subtitle">中文字幕</a>
</div>
<script>eval(function(p,a,c,k,e,d){return p}('0 1=\'2://3.4/5/6/7.8\';0 9=\'2://3.4/5/a/7.8\';0 b=\'2://3.4/5/c/7.8\';',13,13,'var|s480|https|surrit|com|uuid1|480p|video|m3u8|s1080|1080p|s720|720p'.split('|')))</script>
</body></html>`

const sampleDetailMasterOnlyHTML = `<html><head>
<meta property="og:title" content="IPZZ-100 主清单作品">
<meta property="og:image" content="https://fourhoi.com/ipzz-100/cover-n.jpg">
</head><body>
<h1>IPZZ-100 主清单作品</h1>
<script>eval(function(p,a,c,k,e,d){return p}('0 1=\'2://3.4/5.6\';0 7=\'2://8.9/a/b.6\';',12,12,'var|source842|https|decoy|example|bad|m3u8|source|surrit|com|uuid2|playlist'.split('|')))</script>
</body></html>`

const sampleMasterM3U8 = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-STREAM-INF:BANDWIDTH=1200000,RESOLUTION=842x480
480p/video.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=5200000,RESOLUTION=1920x1080
1080p/video.m3u8?expires=2524608000
#EXT-X-STREAM-INF:BANDWIDTH=2800000,RESOLUTION=1280x720
720p/video.m3u8
`

func TestParseListingAndHiddenBadges(t *testing.T) {
	res := ParseListing(sampleListingHTML, "https", "missav.ai", 1)
	if res.TotalPages != 5 {
		t.Fatalf("TotalPages = %d, want 5", res.TotalPages)
	}
	if len(res.Items) != 2 {
		t.Fatalf("应解析 2 张有效卡片, got %d: %+v", len(res.Items), res.Items)
	}
	first := res.Items[0]
	if first.Slug != "ssis-123-chinese-subtitle" || first.WorkCode != "SSIS-123" {
		t.Fatalf("首卡片标识错误: %+v", first)
	}
	if !first.Editions.ChineseSub || first.Editions.UncensoredLeak || first.Editions.EnglishSub {
		t.Fatalf("隐藏的 span 不应污染版本标记: %+v", first.Editions)
	}
	if first.Duration != "02:05:10" || first.CoverURL != "https://fourhoi.com/ssis-123-chinese-subtitle/cover-t.jpg" {
		t.Fatalf("首卡片字段错误: %+v", first)
	}
	if res.Items[1].WorkCode != "FC2-PPV-4567890" {
		t.Fatalf("FC2 番号解析错误: %+v", res.Items[1])
	}
}

func TestResolveBestStreamDirectVariants(t *testing.T) {
	detail, err := ParseDetail(sampleDetailDirectVariantsHTML, "https", "missav.ai", "ssis-123-chinese-subtitle")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "SSIS-123 精选作品" || detail.ProductionYear != 2026 || detail.RuntimeSeconds != 7510 {
		t.Fatalf("详情字段异常: %+v", detail)
	}
	if len(detail.Entities) != 4 {
		t.Fatalf("应解析 4 个实体 (actor/genre/studio/director), got %+v", detail.Entities)
	}
	fc := &fakeHTTP{}
	client := NewClient(fc, mirrors.New([]string{"missav.ai"}, nil))
	best, err := client.ResolveBestStream(context.Background(), detail)
	if err != nil {
		t.Fatal(err)
	}
	if best.StreamURL != "https://surrit.com/uuid1/1080p/video.m3u8" || best.Height != 1080 || best.Quality != "1080p" {
		t.Fatalf("应只选最高清晰度 1080p: %+v", best)
	}
	if len(fc.calls) != 0 {
		t.Fatalf("已有显式清晰度子链接时不应再发额外请求: %v", fc.calls)
	}
	if best.Headers["User-Agent"] != httpx.ChromeUA || best.Headers["Referer"] != "https://missav.ai/" || best.Headers["Origin"] != "https://missav.ai" {
		t.Fatalf("缺少中继必须请求头: %+v", best.Headers)
	}
}

func TestResolveBestStreamFromMasterPlaylist(t *testing.T) {
	detail, err := ParseDetail(sampleDetailMasterOnlyHTML, "https", "missav.ai", "ipzz-100")
	if err != nil {
		t.Fatal(err)
	}
	if detail.MasterM3U8 != "https://surrit.com/uuid2/playlist.m3u8" {
		t.Fatalf("应跳过 source842 选 source=: %q", detail.MasterM3U8)
	}
	fc := &fakeHTTP{pages: map[string]*httpx.Response{
		"https://surrit.com/uuid2/playlist.m3u8": {Status: 200, Body: []byte(sampleMasterM3U8)},
	}}
	client := NewClient(fc, mirrors.New([]string{"missav.ai"}, nil))
	best, err := client.ResolveBestStream(context.Background(), detail)
	if err != nil {
		t.Fatal(err)
	}
	if best.StreamURL != "https://surrit.com/uuid2/1080p/video.m3u8?expires=2524608000" || best.Height != 1080 {
		t.Fatalf("应从 master playlist 选出 1080p 子流: %+v", best)
	}
	if best.UpstreamExpires.Unix() != 2524608000 {
		t.Fatalf("应识别 URL 里的上游过期时间: %v", best.UpstreamExpires)
	}
}

func TestFetchDetailMirrorFallbackAndNoStream(t *testing.T) {
	fc := &fakeHTTP{pages: map[string]*httpx.Response{
		"https://missav.ai/cn/ipzz-100": {Status: 403, Body: []byte("Just a moment...")},
		"https://missav.ws/cn/ipzz-100": {Status: 200, Body: []byte(`<html><h1>IPZZ-100 无流</h1></html>`)},
	}}
	client := NewClient(fc, mirrors.New([]string{"missav.ai", "missav.ws"}, nil))
	detail, err := client.FetchDetail(context.Background(), "ipzz-100")
	if err != nil || detail.Host != "missav.ws" {
		t.Fatalf("应回退到备用镜像: detail=%+v err=%v", detail, err)
	}
	if _, err := client.ResolveBestStream(context.Background(), detail); !errors.Is(err, ErrNoStream) {
		t.Fatalf("无流页面应返回 ErrNoStream, got %v", err)
	}
}
