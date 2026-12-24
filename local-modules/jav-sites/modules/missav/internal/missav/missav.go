// Package missav 实现 MissAV 站点的列表、搜索、详情与最高清晰度 HLS 流解析。
package missav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"javsites/pkg/code"
	"javsites/pkg/httpx"
	"javsites/pkg/mirrors"
	"javsites/pkg/unpack"
)

// DefaultMirrors 是 MissAV 默认有序镜像列表。
var DefaultMirrors = []string{"missav.ai", "missav.ws", "missav123.com", "missav.live"}

// ErrParse 表示拿到页面但未解析出预期结构。
var ErrParse = errors.New("MissAV 页面结构解析失败")

// ErrNotFound 表示影片不存在或编号无效。
var ErrNotFound = errors.New("影片不存在")

// ErrNoStream 表示页面中未找到可用的 HLS 清晰度。
var ErrNoStream = errors.New("此影片没有可用的 HLS 清晰度")

// Category 定义受支持的静态分类/榜单。
type Category struct {
	ID   string
	Name string
	Path string
}

// Categories 是清单声明的 7 个固定分类榜单。
var Categories = []Category{
	{ID: "today-hot", Name: "MissAV 今日热门", Path: "/cn/today-hot"},
	{ID: "weekly-hot", Name: "MissAV 本周热门", Path: "/cn/weekly-hot"},
	{ID: "new", Name: "MissAV 最近更新", Path: "/cn/new"},
	{ID: "release", Name: "MissAV 最新上市", Path: "/cn/release"},
	{ID: "chinese-subtitle", Name: "MissAV 中文字幕", Path: "/cn/chinese-subtitle"},
	{ID: "uncensored-leak", Name: "MissAV 无码流出", Path: "/cn/uncensored-leak"},
	{ID: "uncensored", Name: "MissAV 无码", Path: "/cn/uncensored"},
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
	validSlugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,120}$`)
	cardSlugRe    = regexp.MustCompile(`^/(?:dm\d*/)?(?:(?:cn|ja|en|ko|zh)/)?([a-z0-9][a-z0-9-]{1,120})/?$`)
	pageParamRe   = regexp.MustCompile(`[?&]page=(\d+)`)
	durationRe    = regexp.MustCompile(`\b(?:\d+:)?\d{1,2}:\d{2}\b`)
	entityHrefRe  = regexp.MustCompile(`^/(?:dm\d*/)?cn/(genres|actresses|makers|series|directors|labels)/([^?#]+)$`)
	editionHrefRe = regexp.MustCompile(`/cn/(?:chinese-subtitle|english-subtitle|uncensored-leak|uncensored)(?:[?#]|$)`)

	resM3U8Re    = regexp.MustCompile(`https?://[^'"\s;\\]+/(\d{3,4})p/[^'"\s;\\]+\.m3u8(?:\?[^'"\s;\\]*)?`)
	sourceVarRe  = regexp.MustCompile(`\bsource\s*=\s*['"](https?://[^'"\s;\\]+\.m3u8(?:\?[^'"\s;\\]*)?)['"]`)
	playlistRe   = regexp.MustCompile(`https?://[^'"\s;\\]+/playlist\.m3u8(?:\?[^'"\s;\\]*)?`)
	anyM3U8Re    = regexp.MustCompile(`https?://[^'"\s;\\]+\.m3u8(?:\?[^'"\s;\\]*)?`)
	streamResRe  = regexp.MustCompile(`RESOLUTION=(\d+)x(\d+)`)
	streamBWRe   = regexp.MustCompile(`BANDWIDTH=(\d+)`)
	displayNone  = regexp.MustCompile(`(?i)display\s*:\s*none`)
	reservedSlug = map[string]bool{
		"today-hot": true, "weekly-hot": true, "monthly-hot": true, "new": true,
		"release": true, "chinese-subtitle": true, "english-subtitle": true,
		"uncensored-leak": true, "uncensored": true, "genres": true, "actresses": true,
		"makers": true, "series": true, "directors": true, "labels": true, "search": true,
		"login": true, "register": true, "logout": true, "saved": true,
	}
)

// ValidSlug 校验并规范化 MissAV 视频 slug。
func ValidSlug(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if !validSlugRe.MatchString(v) || reservedSlug[v] {
		return "", false
	}
	return v, true
}

// RelayHeaders 返回宿主中继拉流所需请求头。
func RelayHeaders(host string) map[string]string {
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
	Slug       string
	Title      string
	CoverURL   string
	SourceURL  string
	WorkCode   string
	Duration   string
	Editions   code.Editions
}

// ListingResult 是列表页解析结果。
type ListingResult struct {
	Items      []Card
	Page       int
	TotalPages int
	Host       string
}

// EntityItem 是详情页提取的演员/标签/制作商等实体。
type EntityItem struct {
	Name     string
	Role     string
	SourceID string
}

// StreamVariant 表示一个解析出的 HLS 清晰度候选。
type StreamVariant struct {
	URL    string
	Height int
}

// DetailResult 是详情页解析结果（同步携带页面中解包出的流信息）。
type DetailResult struct {
	Slug           string
	Host           string
	SourceURL      string
	Title          string
	Overview       string
	CoverURL       string
	ReleaseDate    string
	ProductionYear int
	RuntimeSeconds int
	WorkCode       string
	Editions       code.Editions
	Entities       []EntityItem
	MasterM3U8     string
	Variants       []StreamVariant
}

// BestStream 是挑选后的唯一最高清晰度流。
type BestStream struct {
	Slug            string
	Host            string
	StreamURL       string
	Height          int
	Quality         string
	Editions        code.Editions
	Headers         map[string]string
	UpstreamExpires time.Time
}

// Client 封装 MissAV 上游抓取与解析。
type Client struct {
	http    httpx.Client
	mirrors *mirrors.Set
}

// NewClient 创建 MissAV 客户端。
func NewClient(httpClient httpx.Client, mirrorSet *mirrors.Set) *Client {
	if mirrorSet == nil {
		mirrorSet = mirrors.New(nil, DefaultMirrors)
	}
	return &Client{http: httpClient, mirrors: mirrorSet}
}

// Mirrors 返回当前镜像集合。
func (c *Client) Mirrors() *mirrors.Set { return c.mirrors }

func (c *Client) pageHeaders(host string) map[string]string {
	scheme := c.mirrors.Scheme()
	return map[string]string{
		"User-Agent":      httpx.ChromeUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
		"Referer":         scheme + "://" + host + "/",
		"Origin":          scheme + "://" + host,
	}
}

// FetchListing 拉取并解析分类榜单或列表页。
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
		return r.Status == http.StatusOK && len(r.Body) > 0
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
	return c.FetchListing(ctx, "/cn/search/"+url.PathEscape(q), page)
}

// FetchDetail 拉取并解析作品详情页（同时解包页面内流地址）。
func (c *Client) FetchDetail(ctx context.Context, rawSlug string) (DetailResult, error) {
	slug, ok := ValidSlug(rawSlug)
	if !ok {
		return DetailResult{}, ErrNotFound
	}
	resp, host, blocked := c.mirrors.Fetch(ctx, c.http, "/cn/"+slug, c.pageHeaders, func(r *httpx.Response) bool {
		if r.Status != http.StatusOK {
			return false
		}
		body := string(r.Body)
		return strings.Contains(body, "og:title") || strings.Contains(body, "<h1")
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

// ResolveBestStream 从详情结果挑选最高清晰度源；如页面仅给出主清单 playlist.m3u8，
// 则拉取主清单并解析 #EXT-X-STREAM-INF 选出最高分辨率子清单。
func (c *Client) ResolveBestStream(ctx context.Context, detail DetailResult) (BestStream, error) {
	headers := RelayHeaders(detail.Host)
	if len(detail.Variants) > 0 {
		best := detail.Variants[0]
		return BestStream{
			Slug:            detail.Slug,
			Host:            detail.Host,
			StreamURL:       best.URL,
			Height:          best.Height,
			Quality:         formatQuality(best.Height),
			Editions:        detail.Editions,
			Headers:         headers,
			UpstreamExpires: parseStreamExpiry(best.URL),
		}, nil
	}
	if detail.MasterM3U8 == "" {
		return BestStream{}, ErrNoStream
	}
	// 仅拿到 master playlist 时，尝试解析最高分辨率子流
	chosenURL := detail.MasterM3U8
	chosenHeight := 0
	if resp, err := c.http.Do(ctx, http.MethodGet, detail.MasterM3U8, headers, nil); err == nil && resp != nil && resp.Status == http.StatusOK {
		if bestURL, bestH := PickBestVariantFromM3U8(detail.MasterM3U8, string(resp.Body)); bestURL != "" {
			chosenURL = bestURL
			chosenHeight = bestH
		}
	}
	return BestStream{
		Slug:            detail.Slug,
		Host:            detail.Host,
		StreamURL:       chosenURL,
		Height:          chosenHeight,
		Quality:         formatQuality(chosenHeight),
		Editions:        detail.Editions,
		Headers:         headers,
		UpstreamExpires: parseStreamExpiry(chosenURL),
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

// ParseListing 解析列表页卡片与总页数。
func ParseListing(body, scheme, host string, page int) ListingResult {
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return ListingResult{Items: []Card{}, Page: page, TotalPages: page, Host: host}
	}
	seen := map[string]bool{}
	items := []Card{}
	totalPages := page

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "a" {
				if href := attr(n, "href"); href != "" {
					if m := pageParamRe.FindStringSubmatch(href); m != nil {
						if p, err := strconv.Atoi(m[1]); err == nil && p > totalPages {
							totalPages = p
						}
					}
				}
			}
			if hasClass(n, "thumbnail") {
				if card, ok := parseCard(n, scheme, host); ok && !seen[card.Slug] {
					seen[card.Slug] = true
					items = append(items, card)
				}
				return
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)

	return ListingResult{Items: items, Page: page, TotalPages: totalPages, Host: host}
}

func parseCard(cardNode *html.Node, scheme, host string) (Card, bool) {
	var linkNode, fallbackLink, imgNode *html.Node
	var editionParts []string
	var cardText strings.Builder

	var scan func(*html.Node, bool)
	scan = func(n *html.Node, hidden bool) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "template" || tag == "style" {
				return
			}
			isHidden := hidden || hasAttr(n, "hidden") || displayNone.MatchString(attr(n, "style"))
			if tag == "a" && attr(n, "href") != "" {
				if hasClass(n, "text-secondary") && linkNode == nil {
					linkNode = n
				} else if fallbackLink == nil {
					fallbackLink = n
				}
			}
			if tag == "img" && imgNode == nil {
				imgNode = n
			}
			if tag == "span" && !isHidden {
				if t := cleanText(nodeText(n)); t != "" {
					editionParts = append(editionParts, t)
				}
			}
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				scan(ch, isHidden)
			}
			return
		}
		if n.Type == html.TextNode && !hidden {
			cardText.WriteString(n.Data)
			cardText.WriteByte(' ')
		}
	}
	scan(cardNode, false)

	a := linkNode
	if a == nil {
		a = fallbackLink
	}
	if a == nil {
		return Card{}, false
	}
	href := strings.TrimSpace(attr(a, "href"))
	u, err := url.Parse(href)
	if err != nil {
		return Card{}, false
	}
	m := cardSlugRe.FindStringSubmatch(u.Path)
	if m == nil {
		return Card{}, false
	}
	slug, ok := ValidSlug(m[1])
	if !ok {
		return Card{}, false
	}
	title := cleanText(nodeText(a))
	cover := ""
	if imgNode != nil {
		if title == "" {
			title = cleanText(attr(imgNode, "alt"))
		}
		cover = strings.TrimSpace(attr(imgNode, "data-src"))
		if cover == "" {
			cover = strings.TrimSpace(attr(imgNode, "src"))
		}
		if !strings.HasPrefix(cover, "https://") && !strings.HasPrefix(cover, "http://") {
			cover = ""
		}
	}
	if title == "" {
		return Card{}, false
	}
	dur := durationRe.FindString(cardText.String())
	workCode := code.Normalize(slug)
	if workCode == "" {
		workCode = code.Normalize(title)
	}
	editions := code.DetectEditions(slug, strings.Join(editionParts, " "))
	return Card{
		Slug:      slug,
		Title:     title,
		CoverURL:  cover,
		SourceURL: scheme + "://" + host + "/cn/" + slug,
		WorkCode:  code.Display(workCode),
		Duration:  dur,
		Editions:  editions,
	}, true
}

// ParseDetail 解析详情页元数据及解包后的流列表。
func ParseDetail(body, scheme, host, slug string) (DetailResult, error) {
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return DetailResult{}, ErrParse
	}
	var h1Title, ogTitle, ogDesc, ogImage, ogDur, releaseDate string
	var entities []EntityItem
	seenEntity := map[string]bool{}
	var editionHints []string

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "h1":
				if h1Title == "" {
					h1Title = cleanText(nodeText(n))
				}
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
				case "og:video:duration":
					if ogDur == "" {
						ogDur = content
					}
				}
			case "time":
				if releaseDate == "" {
					if dt := strings.TrimSpace(attr(n, "datetime")); len(dt) >= 10 {
						releaseDate = dt[:10]
					}
				}
			case "a":
				href := strings.TrimSpace(attr(n, "href"))
				if href != "" {
					if editionHrefRe.MatchString(href) {
						editionHints = append(editionHints, href)
					}
					if parsed, err := url.Parse(href); err == nil {
						if m := entityHrefRe.FindStringSubmatch(parsed.Path); m != nil {
							name := cleanText(nodeText(n))
							if name != "" {
								role := mapEntityRole(m[1])
								entKey := role + "|" + name
								if !seenEntity[entKey] {
									seenEntity[entKey] = true
									entities = append(entities, EntityItem{
										Name:     name,
										Role:     role,
										SourceID: m[1] + ":" + strings.TrimRight(m[2], "/"),
									})
								}
							}
						}
					}
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)

	title := h1Title
	if title == "" {
		title = ogTitle
	}
	if title == "" {
		return DetailResult{}, ErrNotFound
	}
	var year int
	if len(releaseDate) >= 4 {
		if y, err := strconv.Atoi(releaseDate[:4]); err == nil && y >= 1900 && y <= 2100 {
			year = y
		}
	}
	runtimeSec, _ := strconv.Atoi(ogDur)
	workCode := code.Normalize(slug)
	if workCode == "" {
		workCode = code.Normalize(title)
	}

	master, variants := ExtractStreams(body)
	return DetailResult{
		Slug:           slug,
		Host:           host,
		SourceURL:      scheme + "://" + host + "/cn/" + slug,
		Title:          title,
		Overview:       ogDesc,
		CoverURL:       ogImage,
		ReleaseDate:    releaseDate,
		ProductionYear: year,
		RuntimeSeconds: runtimeSec,
		WorkCode:       code.Display(workCode),
		Editions:       code.DetectEditions(slug, strings.Join(editionHints, " ")),
		Entities:       entities,
		MasterM3U8:     master,
		Variants:       variants,
	}, nil
}

// ExtractStreams 从页面 HTML 中解包提取主清单与按分辨率降序排列的多清晰度 m3u8。
func ExtractStreams(body string) (master string, variants []StreamVariant) {
	blocks := unpack.All(body)
	byHeight := map[int]string{}

	for _, payload := range blocks {
		for _, m := range resM3U8Re.FindAllStringSubmatch(payload, -1) {
			h, err := strconv.Atoi(m[1])
			if err == nil && h >= 240 && h <= 2160 {
				if _, exists := byHeight[h]; !exists {
					byHeight[h] = m[0]
				}
			}
		}
		if master == "" {
			if m := sourceVarRe.FindStringSubmatch(payload); m != nil {
				master = m[1]
			} else if m := playlistRe.FindString(payload); m != "" {
				master = m
			} else if m := anyM3U8Re.FindString(payload); m != "" {
				master = m
			}
		}
	}
	if len(byHeight) > 0 {
		heights := make([]int, 0, len(byHeight))
		for h := range byHeight {
			heights = append(heights, h)
		}
		sort.Sort(sort.Reverse(sort.IntSlice(heights)))
		variants = make([]StreamVariant, 0, len(heights))
		for _, h := range heights {
			variants = append(variants, StreamVariant{URL: byHeight[h], Height: h})
		}
	}
	return master, variants
}

// PickBestVariantFromM3U8 从 HLS 主清单中选择分辨率最高（其次码率最高）的子流绝对 URL。
func PickBestVariantFromM3U8(baseURL, content string) (string, int) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", 0
	}
	lines := strings.Split(content, "\n")
	bestURL := ""
	bestHeight := -1
	bestBW := -1

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			continue
		}
		h, bw := 0, 0
		if m := streamResRe.FindStringSubmatch(line); m != nil {
			h, _ = strconv.Atoi(m[2])
		}
		if m := streamBWRe.FindStringSubmatch(line); m != nil {
			bw, _ = strconv.Atoi(m[1])
		}
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimSpace(lines[j])
			if next == "" || strings.HasPrefix(next, "#") {
				continue
			}
			ref, err := url.Parse(next)
			if err == nil {
				resolved := base.ResolveReference(ref).String()
				if h > bestHeight || (h == bestHeight && bw > bestBW) {
					bestURL = resolved
					bestHeight = h
					bestBW = bw
				}
			}
			i = j
			break
		}
	}
	if bestURL == "" {
		return "", 0
	}
	if bestHeight < 0 {
		bestHeight = 0
	}
	return bestURL, bestHeight
}

func formatQuality(height int) string {
	if height >= 240 && height <= 4320 {
		return fmt.Sprintf("%dp", height)
	}
	return ""
}

func parseStreamExpiry(rawURL string) time.Time {
	u, err := url.Parse(rawURL)
	if err != nil {
		return time.Time{}
	}
	q := u.Query()
	for _, key := range []string{"expires", "exp", "e", "t"} {
		if raw := strings.TrimSpace(q.Get(key)); raw != "" {
			if sec, err := strconv.ParseInt(raw, 10, 64); err == nil && sec > time.Now().Unix() && sec < 4102444800 {
				return time.Unix(sec, 0).UTC()
			}
		}
	}
	return time.Time{}
}

func mapEntityRole(kind string) string {
	switch kind {
	case "actresses":
		return "actor"
	case "directors":
		return "director"
	case "makers", "labels":
		return "studio"
	case "genres":
		return "genre"
	default:
		return "tag"
	}
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, name string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return true
		}
	}
	return false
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

// ParseDurationSeconds 将 hh:mm:ss 或 mm:ss 转为秒，失败返回 0。
func ParseDurationSeconds(raw string) int {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// DrainReadCloser 供辅助清理。
func DrainReadCloser(rc io.ReadCloser) {
	if rc != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(rc, 4096))
		_ = rc.Close()
	}
}
