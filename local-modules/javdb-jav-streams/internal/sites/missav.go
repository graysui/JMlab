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

// MissAV 的镜像，顺序与 UAV-Downloader 的 MIRRORS['missav'] 一致。
var missavDefaultMirrors = []string{"missav.ai", "missav.ws", "missav123.com", "missav.live"}

var (
	// 打包脚本之后的 source=... 地址。只匹配 "source=" 本身，不匹配 source842= 之类变量。
	missavSourceRe = regexp.MustCompile(`source\s*=\s*[\\']*(https?://[^'\\;\s]+\.m3u8)`)
	missavAnyM3u8  = regexp.MustCompile(`(https?://[^'\\;\s]+\.m3u8)`)
	scriptRe       = regexp.MustCompile(`(?s)<script[^>]*>(.*?)</script>`)
	// 搜索结果卡片：链接最后一段必须含数字，且不是 /search/ 页。
	missavLinkRe = regexp.MustCompile(`(?s)<a[^>]+href="([^"]+)"[^>]*>`)
	// 版本后缀，出现在 slug 末尾表示该页面是对应版本。
	missavChineseSuffix = regexp.MustCompile(`-chinese-subtitles?$`)
)

// relayHeaders 是宿主中继拉取 MissAV 流时必须带的请求头。
// 宿主中继只带模块通过 requiredHeaders 给的头，不会补 User-Agent，于是 Go 的默认 UA 会被
// surrit.com 直接 403。实测：Chrome UA + Referer 即 200；缺 UA（或只有 Origin）都是 403。
func relayHeaders(host string) map[string]string {
	return map[string]string{"User-Agent": httpx.ChromeUA, "Referer": "https://" + host + "/", "Origin": "https://" + host}
}

// MissAV 是 missav 的适配器。
type MissAV struct {
	cfg     Config
	mirrors *mirrorSet
}

// NewMissAV 创建 MissAV 适配器。
func NewMissAV(cfg Config) *MissAV {
	return &MissAV{cfg: cfg, mirrors: newMirrorSet(mirrorsOrDefault(cfg.Mirrors, missavDefaultMirrors))}
}

func (m *MissAV) Name() string { return "missav" }

// headers 对应 UAV-Downloader 的 headers_factory：Referer 和 Origin 都是当前镜像。
func (m *MissAV) headers(host string) map[string]string {
	return map[string]string{
		"User-Agent":      httpx.ChromeUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "zh-TW,zh;q=0.9,en;q=0.8",
		"Referer":         "https://" + host + "/",
		"Origin":          "https://" + host,
	}
}

// missavCandidate 是搜索结果中的一条链接。
type missavCandidate struct {
	pageURL string
	slug    string
}

// parseMissAVSearch 解析搜索页，返回候选页面。分类页、搜索页、无数字的 slug 一律丢弃。
func parseMissAVSearch(body, baseHost string) []missavCandidate {
	seen := map[string]bool{}
	var out []missavCandidate
	for _, m := range missavLinkRe.FindAllStringSubmatch(body, -1) {
		href := html.UnescapeString(m[1])
		u, err := url.Parse(href)
		if err != nil {
			continue
		}
		if u.Host == "" {
			u.Scheme, u.Host = "https", baseHost
		}
		if strings.Contains(u.Path, "/search/") {
			continue
		}
		slug := code.SlugOf(u.String())
		if slug == "" || !strings.ContainsAny(slug, "0123456789") {
			continue
		}
		u.RawQuery, u.Fragment = "", ""
		page := u.String()
		if seen[page] {
			continue
		}
		seen[page] = true
		out = append(out, missavCandidate{pageURL: page, slug: slug})
	}
	return out
}

// extractMissAVStream 从视频页取 m3u8：找含 eval 打包和 m3u8 的脚本，解包后匹配。
func extractMissAVStream(body string) (string, bool) {
	for _, s := range scriptRe.FindAllStringSubmatch(body, -1) {
		script := s[1]
		if !strings.Contains(script, "eval(function") || !strings.Contains(script, "m3u8") {
			continue
		}
		unpacked, ok := Unpack(script)
		if !ok {
			continue
		}
		if m := missavSourceRe.FindStringSubmatch(unpacked); m != nil {
			return m[1], true
		}
		if m := missavAnyM3u8.FindStringSubmatch(unpacked); m != nil {
			return m[1], true
		}
	}
	return "", false
}

func validMissAVPage(r *httpx.Response) bool {
	body := string(r.Body)
	return strings.Contains(body, "og:title") && (strings.Contains(body, "m3u8") || strings.Contains(body, "eval(function(p,a,c,k,e,d)"))
}

// Lookup 按番号搜索。同一番号可能有多个版本页（普通、-chinese-subtitle、-uncensored-leak），
// 这里收集全部精确匹配的候选，优先选中字版，其次选普通版；无码流出版不当作普通版。
func (m *MissAV) Lookup(ctx context.Context, normalized string) (*Result, error) {
	if normalized == "" {
		return nil, ErrNotFound
	}
	searchURL := "https://" + m.mirrors.primary() + "/search/" + url.PathEscape(normalized)
	resp, host, blocked := m.mirrors.fetch(ctx, m.cfg.Client, searchURL, m.headers, func(r *httpx.Response) bool {
		return r.Status == 200 && len(r.Body) > 0
	})
	if resp == nil {
		if blocked {
			return nil, httpx.ErrBlocked
		}
		return nil, ErrNotFound
	}
	var chinese, plain *missavCandidate
	for _, c := range parseMissAVSearch(string(resp.Body), host) {
		if !code.Same(c.slug, normalized) {
			continue
		}
		cc := c
		switch {
		case missavChineseSuffix.MatchString(c.slug):
			if chinese == nil {
				chinese = &cc
			}
		case strings.HasSuffix(c.slug, "-uncensored-leak"), strings.HasSuffix(c.slug, "-english-subtitle"), strings.HasSuffix(c.slug, "-english-subtitles"),
			strings.HasSuffix(c.slug, "-reducing-mosaic"), strings.HasSuffix(c.slug, "-reduced-mosaic"):
			// 其他变体不作为普通版。
		default:
			if plain == nil {
				plain = &cc
			}
		}
	}
	pick, isChinese := plain, false
	if chinese != nil {
		pick, isChinese = chinese, true
	}
	if pick == nil {
		return nil, ErrNotFound
	}
	res, err := m.Refresh(ctx, pick.pageURL)
	if err != nil {
		return nil, err
	}
	res.Code = normalized
	res.ChineseSub = isChinese
	return res, nil
}

// Refresh 用页面地址重新取流。主机必须在镜像列表内。
func (m *MissAV) Refresh(ctx context.Context, pageURL string) (*Result, error) {
	if !m.mirrors.contains(pageURL) {
		return nil, ErrParse
	}
	resp, host, blocked := m.mirrors.fetch(ctx, m.cfg.Client, pageURL, m.headers, validMissAVPage)
	if resp == nil {
		if blocked {
			return nil, httpx.ErrBlocked
		}
		return nil, ErrParse
	}
	body := string(resp.Body)
	stream, ok := extractMissAVStream(body)
	if !ok {
		return nil, ErrParse
	}
	res := &Result{
		Site:      "missav",
		PageURL:   swapHost(pageURL, host),
		Host:      host,
		StreamURL: stream,
		Headers:   relayHeaders(host),
	}
	if t := ogTitleRe.FindStringSubmatch(body); t != nil {
		res.TitleOnPage = html.UnescapeString(t[1])
	}
	if i := ogImageRe.FindStringSubmatch(body); i != nil {
		res.CoverURL = html.UnescapeString(i[1])
	}
	return res, nil
}
