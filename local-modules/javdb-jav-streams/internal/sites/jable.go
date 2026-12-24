package sites

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"strings"

	"javdbjav/internal/code"
	"javdbjav/internal/httpx"
)

// Jable 的镜像，顺序与 UAV-Downloader 的 MIRRORS['jable'] 一致。
var jableDefaultMirrors = []string{"jable.tv", "fs1.app"}

// 视频页 slug 只接受一个规范段。
var jableVideoPathRe = regexp.MustCompile(`^/videos/([a-z0-9_-]+)/?$`)

// 搜索结果里的卡片：<div class="detail"><h6 class="title"><a href="...">标题</a></h6>
// 会员专享项的 <a> 内含 ribbon-top-left 角标。RE2 不支持前瞻，所以先按 <a>…</a> 切块再判断。
var (
	jableDetailRe = regexp.MustCompile(`(?s)<div class="detail">\s*<h6[^>]*>\s*<a href="([^"]+)"[^>]*>(.*?)</a>`)
	jableAnchorRe = regexp.MustCompile(`(?s)<a\s+href="([^"]+)"[^>]*>(.*?)</a>`)
	jableMemberRe = regexp.MustCompile(`ribbon-top-left[^>]*>\s*會員`)
)

// Jable 是 jable.tv 的适配器。
type Jable struct {
	cfg     Config
	mirrors *mirrorSet
}

// NewJable 创建 Jable 适配器。
func NewJable(cfg Config) *Jable {
	return &Jable{cfg: cfg, mirrors: newMirrorSet(mirrorsOrDefault(cfg.Mirrors, jableDefaultMirrors))}
}

func (j *Jable) Name() string { return "jable" }

func (j *Jable) headers(string) map[string]string {
	return map[string]string{
		"User-Agent":      httpx.ChromeUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "zh-TW,zh;q=0.9,en;q=0.8",
	}
}

// jableCandidate 是搜索结果中的一张卡片。
type jableCandidate struct {
	pageURL string
	title   string
	slug    string
}

// parseSearch 解析搜索页，丢弃会员专享项。
func parseJableSearch(body, baseHost string) []jableCandidate {
	memberOnly := map[string]bool{}
	for _, m := range jableAnchorRe.FindAllStringSubmatch(body, -1) {
		if jableMemberRe.MatchString(m[2]) {
			memberOnly[html.UnescapeString(m[1])] = true
		}
	}
	var out []jableCandidate
	for _, m := range jableDetailRe.FindAllStringSubmatch(body, -1) {
		href := html.UnescapeString(m[1])
		if memberOnly[href] {
			continue
		}
		u, err := url.Parse(href)
		if err != nil {
			continue
		}
		if u.Host == "" {
			u.Scheme, u.Host = "https", baseHost
		}
		match := jableVideoPathRe.FindStringSubmatch(u.Path)
		if match == nil {
			continue
		}
		u.RawQuery, u.Fragment = "", ""
		out = append(out, jableCandidate{pageURL: u.String(), title: stripTags(m[2]), slug: match[1]})
	}
	return out
}

func stripTags(s string) string {
	s = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s))
}

// jableChineseCatRe 匹配视频页里指向中字分类页的链接。
// 实测：有中字的视频页含 href="…/categories/chinese-subtitle/"，无中字的对照页不含。
// 这是分类归属，等同于 UAV-Downloader 认定的可信证据 jable-category-chinese-subtitle；
// 页面标题或正文里出现的“中文字幕”字样不算（可能是别的含义，也容易被伪造）。
var jableChineseCatRe = regexp.MustCompile(`href="(?:https?://[^"/]+)?/categories/chinese-subtitle/?"`)

func jableHasChineseCategory(body string) bool { return jableChineseCatRe.MatchString(body) }

// parseJablePage 从视频页取标题、封面和首个 m3u8。三者缺一视为解析失败。
func parseJablePage(body string) (title, image, m3u8 string, ok bool) {
	t := ogTitleRe.FindStringSubmatch(body)
	i := ogImageRe.FindStringSubmatch(body)
	m := m3u8Re.FindString(body)
	if t == nil || i == nil || m == "" {
		return "", "", "", false
	}
	return html.UnescapeString(t[1]), html.UnescapeString(i[1]), m, true
}

func validJablePage(r *httpx.Response) bool {
	body := string(r.Body)
	return strings.Contains(body, "og:title") && strings.Contains(body, "m3u8")
}

// Lookup 按番号搜索，只接受番号与榜单一致的候选。
// 中字证据只认中字分类页：先查分类页搜索结果，再查普通搜索结果。
func (j *Jable) Lookup(ctx context.Context, normalized string) (*Result, error) {
	if normalized == "" {
		return nil, ErrNotFound
	}
	searchURL := "https://" + j.mirrors.primary() + "/search/?q=" + url.QueryEscape(normalized)
	resp, host, blocked := j.mirrors.fetch(ctx, j.cfg.Client, searchURL, j.headers, func(r *httpx.Response) bool {
		return strings.Contains(string(r.Body), "list_videos") || strings.Contains(string(r.Body), "site-content")
	})
	if resp == nil {
		if blocked {
			return nil, httpx.ErrBlocked
		}
		return nil, ErrNotFound
	}
	var match *jableCandidate
	for _, c := range parseJableSearch(string(resp.Body), host) {
		if code.Same(c.slug, normalized) || code.Same(c.title, normalized) {
			cc := c
			match = &cc
			break
		}
	}
	if match == nil {
		return nil, ErrNotFound
	}
	res, err := j.Refresh(ctx, match.pageURL)
	if err != nil {
		return nil, err
	}
	// 页面里的番号必须与请求一致，防止搜索结果错配。
	if !code.Same(code.SlugOf(res.PageURL), normalized) && !code.Same(res.TitleOnPage, normalized) {
		return nil, ErrNotFound
	}
	res.Code = normalized
	return res, nil
}

// Refresh 用页面地址重新取流。主机必须在镜像列表内，避免被引到任意地址。
func (j *Jable) Refresh(ctx context.Context, pageURL string) (*Result, error) {
	if !j.mirrors.contains(pageURL) {
		return nil, ErrParse
	}
	resp, host, blocked := j.mirrors.fetch(ctx, j.cfg.Client, pageURL, j.headers, validJablePage)
	if resp == nil {
		if blocked {
			return nil, httpx.ErrBlocked
		}
		return nil, ErrParse
	}
	body := string(resp.Body)
	title, image, m3u8, ok := parseJablePage(body)
	if !ok {
		return nil, ErrParse
	}
	return &Result{
		Site:        "jable",
		PageURL:     swapHost(pageURL, host),
		Host:        host,
		StreamURL:   m3u8,
		CoverURL:    image,
		TitleOnPage: title,
		ChineseSub:  jableHasChineseCategory(body),
		Headers:     nil, // UAV-Downloader 对 Jable 流只带 UA，不带 Referer
	}, nil
}
