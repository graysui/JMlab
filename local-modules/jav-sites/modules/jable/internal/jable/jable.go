// Package jable 实现 Jable 站点的列表、搜索、详情与 HLS 流解析。
//
// 页面有 Cloudflare 防护，调用方须使用 pkg/httpx 的 Browser 模式
// （utls Chrome 指纹）访问；流 CDN 不绑 IP、不要求 Referer，可直连。
package jable

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"javsites/pkg/code"
	"javsites/pkg/httpx"
	"javsites/pkg/mirrors"
)

// DefaultMirrors 是 Jable 默认有序镜像列表。
var DefaultMirrors = []string{"jable.tv", "fs1.app"}

// ErrParse 表示拿到页面但未解析出预期结构。
var ErrParse = errors.New("Jable 页面结构解析失败")

// ErrNotFound 表示影片不存在或编号无效。
var ErrNotFound = errors.New("影片不存在")

// ErrNoStream 表示页面中未找到 HLS 流地址。
var ErrNoStream = errors.New("此影片没有可用的 HLS 播放源")

// Category 定义受支持的静态分类/榜单，路径均经实测可用。
type Category struct {
	ID   string
	Name string
	Path string
}

// Categories 是清单声明的 5 个固定分类榜单。
var Categories = []Category{
	{ID: "hot", Name: "Jable 热门", Path: "/hot/"},
	{ID: "latest-updates", Name: "Jable 最近更新", Path: "/latest-updates/"},
	{ID: "new-release", Name: "Jable 最新上市", Path: "/new-release/"},
	{ID: "chinese-subtitle", Name: "Jable 中文字幕", Path: "/categories/chinese-subtitle/"},
	{ID: "uncensored", Name: "Jable 无码", Path: "/categories/uncensored/"},
}

// CategoryByID 按榜单 ID 查找路径。
func CategoryByID(id string) (Category, bool) {
	for _, c := range Categories {
		if c.ID == id {
			return c, true
		}
	}
	return Category{}, false
}

// RankingIDs 返回所有静态榜单 ID。
func RankingIDs() []string {
	out := make([]string, 0, len(Categories))
	for _, c := range Categories {
		out = append(out, c.ID)
	}
	return out
}

var (
	validSlugRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,120}$`)
	videoPathRe  = regexp.MustCompile(`^/videos/([a-z0-9_-]+)/?$`)
	hlsURLRe     = regexp.MustCompile(`var\s+hlsUrl\s*=\s*['"](https?://[^'"]+\.m3u8(?:\?[^'"]*)?)['"]`)
	anyM3U8Re    = regexp.MustCompile(`https?://[^'"\s;\\]+\.m3u8(?:\?[^'"\s;\\]*)?`)
	pageLinkRe   = regexp.MustCompile(`href="[^"]*/(\d+)/"`)
	durationRe   = regexp.MustCompile(`\b(?:\d+:)?\d{1,2}:\d{2}\b`)
	chineseCatRe = regexp.MustCompile(`href="(?:https?://[^"/]+)?/categories/chinese-subtitle/?"`)
	uncensoredRe = regexp.MustCompile(`href="(?:https?://[^"/]+)?/categories/uncensored/?"`)
	reservedSlug = map[string]bool{
		"hot": true, "new-release": true, "latest-updates": true,
		"categories": true, "tags": true, "models": true, "search": true,
		"login": true, "register": true,
	}
)

// ValidSlug 校验并规范化 Jable 视频 slug。
func ValidSlug(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if !validSlugRe.MatchString(v) || reservedSlug[v] {
		return "", false
	}
	return v, true
}

// DirectHeaders 返回直连拉流的保险请求头（CDN 实测不强制，但带上更稳）。
func DirectHeaders(host string) map[string]string {
	scheme := "https"
	if strings.HasPrefix(host, "127.0.0.1:") || strings.HasPrefix(host, "localhost:") {
		scheme = "http"
	}
	return map[string]string{
		"User-Agent": httpx.ChromeUA,
		"Referer":    scheme + "://" + host + "/",
		"Origin":     scheme + "://" + host,
	}
}

// Card 是列表或搜索页的一条作品摘要。
type Card struct {
	Slug      string
	Title     string
	CoverURL  string
	SourceURL string
	WorkCode  string
	Duration  string
	Editions  code.Editions
}

// ListingResult 是列表页解析结果。
type ListingResult struct {
	Items      []Card
	Page       int
	TotalPages int
	Host       string
}

// EntityItem 是详情页提取的演员/分类/标签等实体。
type EntityItem struct {
	Name      string
	Role      string
	SourceID  string
	AvatarURL string
}

// DetailResult 是详情页解析结果（同步携带页面中的流地址）。
type DetailResult struct {
	Slug        string
	Host        string
	SourceURL   string
	Title       string
	Overview    string
	CoverURL    string
	WorkCode    string
	Editions    code.Editions
	Entities    []EntityItem
	StreamURL   string
	ChineseSub  bool
}

// BestStream 是解析出的直连流。
type BestStream struct {
	Slug      string
	Host      string
	StreamURL string
	Editions  code.Editions
	Headers   map[string]string
}

// Client 封装 Jable 上游抓取与解析。
type Client struct {
	http    httpx.Client
	mirrors *mirrors.Set
}

// NewClient 创建 Jable 客户端。
func NewClient(httpClient httpx.Client, mirrorSet *mirrors.Set) *Client {
	if mirrorSet == nil {
		mirrorSet = mirrors.New(nil, DefaultMirrors)
	}
	return &Client{http: httpClient, mirrors: mirrorSet}
}

func (c *Client) pageHeaders(host string) map[string]string {
	return map[string]string{
		"User-Agent":      httpx.ChromeUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "zh-TW,zh;q=0.9,en;q=0.8",
	}
}

// FetchListing 拉取并解析分类榜单或列表页。分页格式为 ?page=N（实测可用）。
func (c *Client) FetchListing(ctx context.Context, path string, page int) (ListingResult, error) {
	if page < 1 {
		page = 1
	}
	target := path
	if page > 1 {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + "page=" + strconv.Itoa(page)
	}
	resp, host, blocked := c.mirrors.Fetch(ctx, c.http, target, c.pageHeaders, func(r *httpx.Response) bool {
		return r.Status == http.StatusOK && strings.Contains(string(r.Body), "video-img-box")
	})
	if resp == nil {
		if blocked {
			return ListingResult{}, httpx.ErrBlocked
		}
		return ListingResult{}, ErrParse
	}
	if resp.Status == http.StatusNotFound {
		return ListingResult{Items: []Card{}, Page: page, TotalPages: page, Host: host}, nil
	}
	return ParseListing(string(resp.Body), c.mirrors.Scheme(), host, page), nil
}

// Search 执行站内搜索。
func (c *Client) Search(ctx context.Context, query string, page int) (ListingResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return ListingResult{Items: []Card{}, Page: 1, TotalPages: 1}, nil
	}
	return c.FetchListing(ctx, "/search/?q="+url.QueryEscape(q), page)
}

// FetchDetail 拉取并解析作品详情页（同时提取 hlsUrl 流地址）。
func (c *Client) FetchDetail(ctx context.Context, rawSlug string) (DetailResult, error) {
	slug, ok := ValidSlug(rawSlug)
	if !ok {
		return DetailResult{}, ErrNotFound
	}
	resp, host, blocked := c.mirrors.Fetch(ctx, c.http, "/videos/"+slug+"/", c.pageHeaders, func(r *httpx.Response) bool {
		return r.Status == http.StatusOK && strings.Contains(string(r.Body), "og:title")
	})
	if resp == nil {
		if blocked {
			return DetailResult{}, httpx.ErrBlocked
		}
		return DetailResult{}, ErrParse
	}
	if resp.Status == http.StatusNotFound {
		return DetailResult{}, ErrNotFound
	}
	return ParseDetail(string(resp.Body), c.mirrors.Scheme(), host, slug)
}

// ResolveBestStream 从详情结果给出直连流（页面 hlsUrl 即完整清单）。
func (c *Client) ResolveBestStream(_ context.Context, detail DetailResult) (BestStream, error) {
	if detail.StreamURL == "" {
		return BestStream{}, ErrNoStream
	}
	return BestStream{
		Slug:      detail.Slug,
		Host:      detail.Host,
		StreamURL: detail.StreamURL,
		Editions:  detail.Editions,
		Headers:   DirectHeaders(detail.Host),
	}, nil
}

// ProbeStream 对目标 m3u8 地址执行轻量有界探测。
func (c *Client) ProbeStream(ctx context.Context, streamURL string, headers map[string]string) (healthy bool, statusCode int, errMsg string) {
	resp, err := c.http.Do(ctx, http.MethodGet, streamURL, headers, nil)
	if err != nil {
		return false, 0, "媒体清单请求失败"
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return false, resp.Status, fmt.Sprintf("上游返回 HTTP %d", resp.Status)
	}
	body := strings.TrimPrefix(string(resp.Body), "\xef\xbb\xbf")
	if !strings.HasPrefix(strings.TrimSpace(body), "#EXTM3U") {
		return false, resp.Status, "上游响应不是有效的 HLS 清单"
	}
	return true, resp.Status, ""
}

// ParseListing 解析列表页卡片与总页数。卡片结构：
// div.video-img-box > div.img-box > a[href=/videos/{slug}/] > img.lazyload[data-src]
// div.detail > h6.title > a，时长在 span.label。
func ParseListing(body, scheme, host string, page int) ListingResult {
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return ListingResult{Items: []Card{}, Page: page, TotalPages: page, Host: host}
	}
	seen := map[string]bool{}
	items := []Card{}
	totalPages := page
	for _, m := range pageLinkRe.FindAllStringSubmatch(body, -1) {
		if p, err := strconv.Atoi(m[1]); err == nil && p > totalPages && p < 10000 {
			totalPages = p
		}
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && hasClass(n, "video-img-box") {
			if card, ok := parseCard(n, scheme, host); ok && !seen[card.Slug] {
				seen[card.Slug] = true
				items = append(items, card)
			}
			return
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)
	return ListingResult{Items: items, Page: page, TotalPages: totalPages, Host: host}
}

func parseCard(cardNode *html.Node, scheme, host string) (Card, bool) {
	var slug, title, cover, duration string
	memberOnly := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "a":
				if href := strings.TrimSpace(attr(n, "href")); href != "" && slug == "" {
					if u, err := url.Parse(href); err == nil {
						if m := videoPathRe.FindStringSubmatch(u.Path); m != nil {
							slug = m[1]
						}
					}
				}
				if hasClass(n, "title") || (n.Parent != nil && hasClass(n.Parent, "title")) {
					if t := cleanText(nodeText(n)); t != "" {
						title = t
					}
				}
			case "img":
				if cover == "" {
					cover = strings.TrimSpace(attr(n, "data-src"))
					if cover == "" && !strings.Contains(attr(n, "src"), "placeholder") {
						cover = strings.TrimSpace(attr(n, "src"))
					}
				}
			case "span":
				if hasClass(n, "label") && duration == "" {
					duration = durationRe.FindString(cleanText(nodeText(n)))
				}
				if hasClass(n, "ribbon-top-left") && strings.Contains(nodeText(n), "會員") {
					memberOnly = true
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(cardNode)
	if memberOnly || title == "" {
		return Card{}, false
	}
	slug, ok := ValidSlug(slug)
	if !ok {
		return Card{}, false
	}
	if !strings.HasPrefix(cover, "https://") && !strings.HasPrefix(cover, "http://") {
		cover = ""
	}
	workCode := code.Normalize(slug)
	if workCode == "" {
		workCode = code.Normalize(title)
	}
	return Card{
		Slug:      slug,
		Title:     title,
		CoverURL:  cover,
		SourceURL: scheme + "://" + host + "/videos/" + slug + "/",
		WorkCode:  code.Display(workCode),
		Duration:  duration,
		Editions:  code.DetectEditions(slug, title),
	}, true
}

// ParseDetail 解析详情页元数据及 hlsUrl 流地址。
func ParseDetail(body, scheme, host, slug string) (DetailResult, error) {
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return DetailResult{}, ErrParse
	}
	var ogTitle, ogDesc, ogImage string
	var entities []EntityItem
	seenEntity := map[string]bool{}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "meta":
				prop := strings.ToLower(strings.TrimSpace(attr(n, "property")))
				content := strings.TrimSpace(attr(n, "content"))
				switch prop {
				case "og:title":
					if ogTitle == "" {
						ogTitle = content
					}
				case "og:description":
					if ogDesc == "" {
						ogDesc = content
					}
				case "og:image":
					if ogImage == "" {
						ogImage = content
					}
				}
			case "a":
				href := strings.TrimSpace(attr(n, "href"))
				if href == "" {
					break
				}
				u, err := url.Parse(href)
				if err != nil {
					break
				}
				parts := strings.Split(strings.Trim(u.Path, "/"), "/")
				if len(parts) != 2 {
					break
				}
				role := map[string]string{"models": "actor", "categories": "genre", "tags": "tag"}[parts[0]]
				if role == "" {
					break
				}
				name := cleanText(nodeText(n))
				avatar := ""
				// 演员链接内常只有头像 img，名字在 title 属性里
				var scan func(*html.Node)
				scan = func(cur *html.Node) {
					if cur.Type == html.ElementNode {
						if t := strings.TrimSpace(attr(cur, "title")); t != "" && name == "" {
							name = t
						}
						if strings.ToLower(cur.Data) == "img" && avatar == "" {
							avatar = strings.TrimSpace(attr(cur, "src"))
						}
					}
					for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
						scan(ch)
					}
				}
				scan(n)
				if name == "" {
					break
				}
				key := role + "|" + name
				if !seenEntity[key] {
					seenEntity[key] = true
					entities = append(entities, EntityItem{
						Name:      name,
						Role:      role,
						SourceID:  parts[0] + ":" + parts[1],
						AvatarURL: avatar,
					})
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)

	if ogTitle == "" {
		return DetailResult{}, ErrNotFound
	}
	workCode := code.Normalize(slug)
	if workCode == "" {
		workCode = code.Normalize(ogTitle)
	}
	editions := code.DetectEditions(slug, ogTitle)
	// 中字/无码以分类链接为可信证据，标题字样不算
	editions.ChineseSub = chineseCatRe.MatchString(body)
	if uncensoredRe.MatchString(body) {
		editions.Uncensored = true
	}
	return DetailResult{
		Slug:       slug,
		Host:       host,
		SourceURL:  scheme + "://" + host + "/videos/" + slug + "/",
		Title:      ogTitle,
		Overview:   ogDesc,
		CoverURL:   ogImage,
		WorkCode:   code.Display(workCode),
		Editions:   editions,
		Entities:   entities,
		StreamURL:  ExtractStreamURL(body),
		ChineseSub: editions.ChineseSub,
	}, nil
}

// ExtractStreamURL 从页面 HTML 提取 var hlsUrl 流地址，兜底取首个 m3u8。
func ExtractStreamURL(body string) string {
	if m := hlsURLRe.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return anyM3U8Re.FindString(body)
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, className string) bool {
	for _, part := range strings.Fields(attr(n, "class")) {
		if part == className {
			return true
		}
	}
	return false
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func cleanText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
