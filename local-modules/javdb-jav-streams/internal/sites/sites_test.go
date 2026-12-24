package sites

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"javdbjav/internal/httpx"
)

// fakeWeb 按 URL 返回预设页面，记录请求头，用来模拟站点而不发真实网络请求。
type fakeWeb struct {
	mu    sync.Mutex
	pages map[string]*httpx.Response
	calls []string
	hdrs  []map[string]string
}

func (f *fakeWeb) Do(_ context.Context, _ string, rawURL string, header map[string]string, _ io.Reader) (*httpx.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, rawURL)
	f.hdrs = append(f.hdrs, header)
	if r, ok := f.pages[rawURL]; ok {
		return r, nil
	}
	return &httpx.Response{Status: 404, Body: []byte("not found"), URL: rawURL}, nil
}

func page(body string) *httpx.Response { return &httpx.Response{Status: 200, Body: []byte(body)} }

func cf() *httpx.Response {
	return &httpx.Response{Status: 403, Body: []byte("<title>Just a moment...</title>")}
}

// ---- Jable ----

const jableSearchHTML = `<div id="list_videos_videos_list_search_result">
<div class="video-img-box"><div class="detail"><h6 class="title"><a href="https://jable.tv/videos/abc-123/">ABC-123 某作品</a></h6></div></div>
<div class="video-img-box"><div class="detail"><h6 class="title"><a href="https://jable.tv/videos/abc-124/">ABC-124 另一部</a></h6></div></div>
</div>`

const jableVideoHTML = `<html><head>
<meta property="og:title" content="ABC-123 某作品">
<meta property="og:image" content="https://assets.jable.tv/abc-123.jpg">
</head><script>var hlsUrl = 'https://hls.example-cdn.com/abc-123/index.m3u8';</script></html>`

func newJableWith(pages map[string]*httpx.Response) (*Jable, *fakeWeb) {
	web := &fakeWeb{pages: pages}
	return NewJable(Config{Client: web, Mirrors: []string{"jable.tv"}}), web
}

func TestJableLookupHit(t *testing.T) {
	j, _ := newJableWith(map[string]*httpx.Response{
		"https://jable.tv/search/?q=abc-123": page(jableSearchHTML),
		"https://jable.tv/videos/abc-123/":   page(jableVideoHTML),
	})
	res, err := j.Lookup(context.Background(), "abc-123")
	if err != nil {
		t.Fatal(err)
	}
	if res.StreamURL != "https://hls.example-cdn.com/abc-123/index.m3u8" {
		t.Errorf("StreamURL = %q", res.StreamURL)
	}
	if res.PageURL != "https://jable.tv/videos/abc-123/" || res.Site != "jable" || res.Code != "abc-123" {
		t.Errorf("%+v", res)
	}
	if res.ChineseSub {
		t.Error("分类页没有该番号，不应标记中字")
	}
	if len(res.Headers) != 0 {
		t.Errorf("Jable 流只带 UA，不应有 Referer：%v", res.Headers)
	}
}

// jableVideoWithCategory 构造带中字分类链接的视频页（与真实页面一致：标签区含指向分类页的 <a>）。
func jableVideoWithCategory(host string) string {
	return strings.Replace(jableVideoHTML, "</head>", "</head><body><a href=\"https://"+host+"/categories/chinese-subtitle/\">中文字幕</a></body>", 1)
}

func TestJableChineseSubFromCategoryLinkOnVideoPage(t *testing.T) {
	j, _ := newJableWith(map[string]*httpx.Response{
		"https://jable.tv/search/?q=abc-123": page(jableSearchHTML),
		"https://jable.tv/videos/abc-123/":   page(jableVideoWithCategory("jable.tv")),
	})
	res, err := j.Lookup(context.Background(), "abc-123")
	if err != nil || !res.ChineseSub {
		t.Fatalf("视频页含中字分类链接应判为中字: res=%+v err=%v", res, err)
	}
}

func TestJableChineseSubAcceptsRelativeAndOtherMirrorLinks(t *testing.T) {
	for _, href := range []string{"/categories/chinese-subtitle/", "/categories/chinese-subtitle", "https://fs1.app/categories/chinese-subtitle/"} {
		if !jableHasChineseCategory(`<a href="` + href + `">x</a>`) {
			t.Errorf("%q 应被识别", href)
		}
	}
}

func TestJableTitleKeywordIsNotSubtitleEvidence(t *testing.T) {
	// 搜索卡片标题、视频页标题与正文里出现“中文字幕”，但没有分类链接：不能当作中字证据。
	search := strings.Replace(jableSearchHTML, "ABC-123 某作品", "ABC-123 某作品 中文字幕", 1)
	video := strings.Replace(jableVideoHTML, "ABC-123 某作品", "ABC-123 某作品 中文字幕", 1) + "<p>附带中文字幕说明 chinese-subtitle</p>"
	j, _ := newJableWith(map[string]*httpx.Response{
		"https://jable.tv/search/?q=abc-123": page(search),
		"https://jable.tv/videos/abc-123/":   page(video),
	})
	res, err := j.Lookup(context.Background(), "abc-123")
	if err != nil || res.ChineseSub {
		t.Fatalf("标题和正文关键字不应算中字: res=%+v err=%v", res, err)
	}
}

func TestJableChineseSubRejectsLookalikeLinks(t *testing.T) {
	for _, body := range []string{
		`<a href="/tags/chinese-subtitle/">x</a>`,
		`<a href="/categories/chinese-subtitle-extra/">x</a>`,
		`<a href="/categories/uncensored/">x</a>`,
		`<span>/categories/chinese-subtitle/</span>`,
		"",
	} {
		if jableHasChineseCategory(body) {
			t.Errorf("%q 不应被识别为中字", body)
		}
	}
}

func TestJableChineseSubDoesNotCostExtraRequests(t *testing.T) {
	j, web := newJableWith(map[string]*httpx.Response{
		"https://jable.tv/search/?q=abc-123": page(jableSearchHTML),
		"https://jable.tv/videos/abc-123/":   page(jableVideoHTML),
	})
	if _, err := j.Lookup(context.Background(), "abc-123"); err != nil {
		t.Fatal(err)
	}
	if len(web.calls) != 2 {
		t.Fatalf("查找应只请求搜索页和视频页共 2 次，实际 %d: %v", len(web.calls), web.calls)
	}
}

func TestJableNeverReturnsWrongCode(t *testing.T) {
	j, _ := newJableWith(map[string]*httpx.Response{
		"https://jable.tv/search/?q=abc-999": page(jableSearchHTML), // 只有 abc-123/abc-124
	})
	if _, err := j.Lookup(context.Background(), "abc-999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestJableSkipsMemberOnly(t *testing.T) {
	search := `<div id="list_videos_x">
<a href="https://jable.tv/videos/abc-123/"><div class="ribbon-top-left">會員</div></a>
<div class="video-img-box"><div class="detail"><h6><a href="https://jable.tv/videos/abc-123/">ABC-123 會員專享</a></h6></div></div></div>`
	j, _ := newJableWith(map[string]*httpx.Response{"https://jable.tv/search/?q=abc-123": page(search)})
	if _, err := j.Lookup(context.Background(), "abc-123"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("会员专享应被跳过: err = %v", err)
	}
}

func TestJableBlockedIsReported(t *testing.T) {
	j, _ := newJableWith(map[string]*httpx.Response{"https://jable.tv/search/?q=abc-123": cf()})
	if _, err := j.Lookup(context.Background(), "abc-123"); !errors.Is(err, httpx.ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}
}

func TestJablePageWithoutM3u8IsParseError(t *testing.T) {
	j, _ := newJableWith(map[string]*httpx.Response{
		"https://jable.tv/videos/abc-123/": page(`<meta property="og:title" content="x"><meta property="og:image" content="y">`),
	})
	if _, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/"); !errors.Is(err, ErrParse) {
		t.Fatalf("err = %v, want ErrParse", err)
	}
}

func TestJableRefreshRejectsForeignHost(t *testing.T) {
	j, web := newJableWith(nil)
	for _, bad := range []string{
		"https://evil.example.com/videos/abc-123/",
		"http://jable.tv/videos/abc-123/",
		"https://user:pw@jable.tv/videos/abc-123/",
		"https://169.254.169.254/latest/meta-data",
		"file:///etc/passwd",
	} {
		if _, err := j.Refresh(context.Background(), bad); err == nil {
			t.Errorf("%q 应被拒绝", bad)
		}
	}
	if len(web.calls) != 0 {
		t.Errorf("被拒绝的地址不应发出请求: %v", web.calls)
	}
}

func TestJableMirrorFallback(t *testing.T) {
	web := &fakeWeb{pages: map[string]*httpx.Response{
		"https://jable.tv/videos/abc-123/": cf(),
		"https://fs1.app/videos/abc-123/":  page(jableVideoHTML),
	}}
	j := NewJable(Config{Client: web, Mirrors: []string{"jable.tv", "fs1.app"}})
	res, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/")
	if err != nil {
		t.Fatal(err)
	}
	if res.Host != "fs1.app" || !strings.HasPrefix(res.PageURL, "https://fs1.app/") {
		t.Errorf("应落到备用镜像: %+v", res)
	}
}

// ---- MissAV ----

func missavVideoHTML(host string) string {
	payload := `var source842='https://decoy.example/x.m3u8';var source='https://surrit.com/abc-123/playlist.m3u8';player.src(source)`
	return `<html><head><meta property="og:title" content="ABC-123 某作品"><meta property="og:image" content="https://fourhoi.com/abc-123/cover-n.jpg"></head><script>` +
		pack(payload, 62) + `</script></html>`
}

func missavSearchHTML(host string, slugs ...string) string {
	var b strings.Builder
	b.WriteString(`<div class="thumbnail">`)
	for _, s := range slugs {
		b.WriteString(`<a href="https://` + host + `/` + s + `">x</a>`)
	}
	b.WriteString(`<a href="https://` + host + `/search/abc">搜索</a><a href="https://` + host + `/dm278/chinese-subtitle">分类</a></div>`)
	return b.String()
}

func newMissAVWith(pages map[string]*httpx.Response) (*MissAV, *fakeWeb) {
	web := &fakeWeb{pages: pages}
	return NewMissAV(Config{Client: web, Mirrors: []string{"missav.ai"}}), web
}

func TestMissAVLookupPlain(t *testing.T) {
	m, _ := newMissAVWith(map[string]*httpx.Response{
		"https://missav.ai/search/abc-123": page(missavSearchHTML("missav.ai", "abc-123", "abc-124")),
		"https://missav.ai/abc-123":        page(missavVideoHTML("missav.ai")),
	})
	res, err := m.Lookup(context.Background(), "abc-123")
	if err != nil {
		t.Fatal(err)
	}
	if res.StreamURL != "https://surrit.com/abc-123/playlist.m3u8" {
		t.Errorf("应取 source= 而不是 source842=：%q", res.StreamURL)
	}
	if res.ChineseSub {
		t.Error("普通版不应标记中字")
	}
	if res.Headers["Referer"] != "https://missav.ai/" || res.Headers["Origin"] != "https://missav.ai" {
		t.Errorf("需要 Referer 和 Origin：%v", res.Headers)
	}
	// 宿主中继不会补 User-Agent；缺它时 surrit.com 返回 403（真实站点实测）。
	if res.Headers["User-Agent"] != httpx.ChromeUA {
		t.Errorf("必须带浏览器 User-Agent，否则宿主中继会被 CDN 拒绝：%v", res.Headers)
	}
	if len(res.Headers) > 12 {
		t.Errorf("宿主限制请求头不超过 12 个：%d", len(res.Headers))
	}
}

func TestMissAVPrefersChineseSubtitleVersion(t *testing.T) {
	m, _ := newMissAVWith(map[string]*httpx.Response{
		"https://missav.ai/search/abc-123":           page(missavSearchHTML("missav.ai", "abc-123", "abc-123-chinese-subtitle", "abc-123-uncensored-leak")),
		"https://missav.ai/abc-123-chinese-subtitle": page(missavVideoHTML("missav.ai")),
		"https://missav.ai/abc-123":                  page(missavVideoHTML("missav.ai")),
	})
	res, err := m.Lookup(context.Background(), "abc-123")
	if err != nil {
		t.Fatal(err)
	}
	if !res.ChineseSub || !strings.HasSuffix(res.PageURL, "-chinese-subtitle") {
		t.Errorf("应选中字版: %+v", res)
	}
}

func TestMissAVUncensoredLeakIsNotPlainVersion(t *testing.T) {
	m, _ := newMissAVWith(map[string]*httpx.Response{
		"https://missav.ai/search/abc-123": page(missavSearchHTML("missav.ai", "abc-123-uncensored-leak")),
	})
	if _, err := m.Lookup(context.Background(), "abc-123"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("只有无码流出版时不应当作普通版: err = %v", err)
	}
}

func TestMissAVNeverReturnsWrongCode(t *testing.T) {
	m, _ := newMissAVWith(map[string]*httpx.Response{
		"https://missav.ai/search/abc-999": page(missavSearchHTML("missav.ai", "abc-123", "abc-124")),
	})
	if _, err := m.Lookup(context.Background(), "abc-999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestMissAVIgnoresCategoryAndSearchLinks(t *testing.T) {
	body := missavSearchHTML("missav.ai") // 只有搜索页和分类页链接
	if got := parseMissAVSearch(body, "missav.ai"); len(got) != 0 {
		t.Errorf("分类页和搜索页链接应被丢弃: %v", got)
	}
}

func TestMissAVBlockedIsReported(t *testing.T) {
	m, _ := newMissAVWith(map[string]*httpx.Response{"https://missav.ai/search/abc-123": cf()})
	if _, err := m.Lookup(context.Background(), "abc-123"); !errors.Is(err, httpx.ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}
}

func TestMissAVRefreshRejectsForeignHost(t *testing.T) {
	m, web := newMissAVWith(nil)
	for _, bad := range []string{"https://evil.example.com/abc-123", "http://missav.ai/abc-123", "https://missav.ai.evil.com/abc-123"} {
		if _, err := m.Refresh(context.Background(), bad); err == nil {
			t.Errorf("%q 应被拒绝", bad)
		}
	}
	if len(web.calls) != 0 {
		t.Errorf("被拒绝的地址不应发出请求: %v", web.calls)
	}
}

func TestMissAVRequestSendsRefererAndOrigin(t *testing.T) {
	m, web := newMissAVWith(map[string]*httpx.Response{
		"https://missav.ai/abc-123": page(missavVideoHTML("missav.ai")),
	})
	if _, err := m.Refresh(context.Background(), "https://missav.ai/abc-123"); err != nil {
		t.Fatal(err)
	}
	if web.hdrs[0]["Referer"] != "https://missav.ai/" || web.hdrs[0]["Origin"] != "https://missav.ai" {
		t.Errorf("请求头 = %v", web.hdrs[0])
	}
}

func TestMissAVFallsBackToAnyM3u8WhenNoSourceVariable(t *testing.T) {
	payload := `player.load('https://cdn.example/abc-123/video.m3u8')`
	body := `<meta property="og:title" content="t"><script>` + pack(payload, 36) + `</script>`
	if got, ok := extractMissAVStream(body); !ok || got != "https://cdn.example/abc-123/video.m3u8" {
		t.Errorf("got %q ok=%v", got, ok)
	}
}

func TestMirrorConfigSanitized(t *testing.T) {
	got := mirrorsOrDefault([]string{"https://good.example/", "bad/path", "a@b.com", "", " ok.example:8443 "}, []string{"d.example"})
	want := []string{"good.example", "ok.example:8443"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := mirrorsOrDefault([]string{"bad/path"}, []string{"d.example"}); len(got) != 1 || got[0] != "d.example" {
		t.Errorf("全部非法时应回落默认值: %v", got)
	}
}

// ---- 镜像并行与粘性 ----

// slowWeb 对每个 URL 按配置延迟后返回，用来验证镜像是并行而不是串行尝试。
type slowWeb struct {
	mu     sync.Mutex
	delay  map[string]time.Duration
	pages  map[string]*httpx.Response
	calls  []string
	cancel map[string]bool
}

func (f *slowWeb) Do(ctx context.Context, _ string, rawURL string, _ map[string]string, _ io.Reader) (*httpx.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, rawURL)
	d := f.delay[rawURL]
	r := f.pages[rawURL]
	f.mu.Unlock()
	select {
	case <-time.After(d):
	case <-ctx.Done():
		f.mu.Lock()
		if f.cancel == nil {
			f.cancel = map[string]bool{}
		}
		f.cancel[rawURL] = true
		f.mu.Unlock()
		return nil, ctx.Err()
	}
	if r == nil {
		return &httpx.Response{Status: 404, Body: []byte("not found")}, nil
	}
	return r, nil
}

func TestMirrorsFallbackSequentially(t *testing.T) {
	web := &slowWeb{
		delay: map[string]time.Duration{
			"https://jable.tv/videos/abc-123/": 600 * time.Millisecond, // 被拦截，但要 600ms 才返回
			"https://fs1.app/videos/abc-123/":  100 * time.Millisecond,
		},
		pages: map[string]*httpx.Response{
			"https://jable.tv/videos/abc-123/": cf(),
			"https://fs1.app/videos/abc-123/":  page(jableVideoHTML),
		},
	}
	j := NewJable(Config{Client: web, Mirrors: []string{"jable.tv", "fs1.app"}})
	start := time.Now()
	res, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/")
	elapsed := time.Since(start)
	if err != nil || res.Host != "fs1.app" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if elapsed < 650*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("应有序尝试镜像，耗时 %v", elapsed)
	}
}

func TestHealthyPrimaryDoesNotRequestBackup(t *testing.T) {
	web := &slowWeb{
		delay: map[string]time.Duration{
			"https://jable.tv/videos/abc-123/": 50 * time.Millisecond,
			"https://fs1.app/videos/abc-123/":  50 * time.Millisecond,
		},
		pages: map[string]*httpx.Response{
			"https://jable.tv/videos/abc-123/": page(jableVideoHTML),
			"https://fs1.app/videos/abc-123/":  page(jableVideoHTML),
		},
	}
	j := NewJable(Config{Client: web, Mirrors: []string{"jable.tv", "fs1.app"}})
	start := time.Now()
	if _, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/"); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("不应等待较慢的镜像")
	}
	time.Sleep(100 * time.Millisecond)
	web.mu.Lock()
	n := len(web.calls)
	web.mu.Unlock()
	if n != 1 {
		t.Error("主镜像成功后不应请求备用镜像")
	}
}

func TestAllMirrorsBlockedReportsBlocked(t *testing.T) {
	web := &slowWeb{pages: map[string]*httpx.Response{
		"https://jable.tv/videos/abc-123/": cf(),
		"https://fs1.app/videos/abc-123/":  cf(),
	}}
	j := NewJable(Config{Client: web, Mirrors: []string{"jable.tv", "fs1.app"}})
	if _, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/"); !errors.Is(err, httpx.ErrBlocked) {
		t.Fatalf("err = %v, want ErrBlocked", err)
	}
}

func TestMirrorWithOnlyInvalidPagesIsNotReportedAsBlocked(t *testing.T) {
	web := &slowWeb{pages: map[string]*httpx.Response{
		"https://jable.tv/videos/abc-123/": page("<html>没有 m3u8 也没有 og</html>"),
	}}
	j := NewJable(Config{Client: web, Mirrors: []string{"jable.tv"}})
	if _, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/"); !errors.Is(err, ErrParse) {
		t.Fatalf("真实页面但结构不符应为 ErrParse，而不是被拦截: %v", err)
	}
}

func TestStickyMirrorAvoidsOtherRequests(t *testing.T) {
	web := &slowWeb{pages: map[string]*httpx.Response{
		"https://jable.tv/videos/abc-123/": cf(),
		"https://fs1.app/videos/abc-123/":  page(jableVideoHTML),
	}}
	j := NewJable(Config{Client: web, Mirrors: []string{"jable.tv", "fs1.app"}})
	if _, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/"); err != nil {
		t.Fatal(err)
	}
	if got := j.mirrors.preferred(); got != "fs1.app" {
		t.Fatalf("应记住成功的镜像，得到 %q", got)
	}
	// 并行发起时请求到达顺序取决于调度，不可断言；粘性体现在尝试顺序 hosts() 上。
	if got := j.mirrors.hosts(); len(got) != 2 || got[0] != "fs1.app" || got[1] != "jable.tv" {
		t.Errorf("粘性镜像应排第一，其余仍保留作竞速: %v", got)
	}
	// 粘性镜像之外的镜像仍会被同时请求，所以首选镜像失效后能自动恢复。
	// 先等第一轮里被取消的请求收尾，否则它晚到的记录会混进第二轮的计数。
	time.Sleep(100 * time.Millisecond)
	web.mu.Lock()
	web.calls = nil
	web.mu.Unlock()
	if _, err := j.Refresh(context.Background(), "https://jable.tv/videos/abc-123/"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	web.mu.Lock()
	n := len(web.calls)
	web.mu.Unlock()
	if n != 1 {
		t.Errorf("成功镜像可用时只应请求 1 个，实际 %d 个: %v", n, web.calls)
	}
}

func TestMissAVLookupFitsDiscoverBudgetWhenFirstMirrorIsBlocked(t *testing.T) {
	web := &slowWeb{
		delay: map[string]time.Duration{
			"https://missav.ai/search/abc-123":     500 * time.Millisecond,
			"https://missav123.com/search/abc-123": 700 * time.Millisecond,
			"https://missav.ai/abc-123":            500 * time.Millisecond,
			"https://missav123.com/abc-123":        300 * time.Millisecond,
		},
		pages: map[string]*httpx.Response{
			"https://missav.ai/search/abc-123":     cf(),
			"https://missav123.com/search/abc-123": page(missavSearchHTML("missav123.com", "abc-123")),
			"https://missav.ai/abc-123":            cf(),
			"https://missav123.com/abc-123":        page(missavVideoHTML("missav123.com")),
		},
	}
	m := NewMissAV(Config{Client: web, Mirrors: []string{"missav.ai", "missav123.com"}})
	ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := m.Lookup(ctx, "abc-123")
	if err != nil {
		t.Fatalf("在 1.8 秒预算内应完成（搜索 0.7s + 视频页 0.3s）: %v（耗时 %v）", err, time.Since(start))
	}
	if res.Host != "missav123.com" {
		t.Errorf("Host = %q", res.Host)
	}
}
