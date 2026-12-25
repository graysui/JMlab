// Package olevod 实现欧乐影院（olevod.com）公开目录、搜索、详情与播放源解析。
//
// 接口来自参考客户端 abdvl/olevod-tv-app 的实现：
//   - API 基址 https://api.olelive.com，图片基址由 /v1/pub/index/data 的 image_base 决定
//   - GET 请求附带 _vv 时间签名；请求带 Referer 与客户端 UA
//   - 搜索、筛选、详情均返回 {code,data,msg} 包裹，code != 0 为业务失败
//   - 详情中的 urls[] 即选集，每项包含标题与 HLS/MP4 地址
package olevod

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"javsites/pkg/httpx"
)

const (
	// DefaultAPIBase 是欧乐公开接口基址。
	DefaultAPIBase = "https://api.olelive.com"
	// DefaultWebBase 是欧乐网站基址，用于 Referer 与详情页链接。
	DefaultWebBase = "https://www.olevod.com"
	// DefaultImageBase 是未读取到全局配置时的图片基址。
	DefaultImageBase = "https://static.olelive.com"
	// UserAgent 与参考客户端保持一致；媒体 CDN 也使用同一 UA 与 Referer。
	UserAgent = "Mozilla/5.0 OlevodTV/0.1"
)

var (
	// ErrNotFound 表示影片不存在或编号无效。
	ErrNotFound = errors.New("欧乐影片不存在")
	// ErrNoStream 表示当前条目没有可用播放源。
	ErrNoStream = errors.New("此影片没有可用的播放源")
	// ErrBadResponse 表示上游返回了无法识别的数据。
	ErrBadResponse = errors.New("欧乐返回了无法识别的数据")
	// ErrBadQuery 表示筛选参数不在已验证范围内。
	ErrBadQuery = errors.New("欧乐筛选参数无效")
)

// APIError 是上游业务 code 非 0 的错误。错误文本不包含上游 msg，避免回显服务端信息。
type APIError struct {
	Code int
}

func (e *APIError) Error() string {
	return "欧乐接口请求未完成（网站代码 " + strconv.Itoa(e.Code) + "）"
}

// UpstreamError 是上游 HTTP 非 2xx 错误，仅保留状态码。
type UpstreamError struct {
	Status int
}

func (e *UpstreamError) Error() string {
	return "欧乐服务暂时不可用（HTTP " + strconv.Itoa(e.Status) + "）"
}

// SignatureAt 复现网站 GET 请求的 _vv 签名（参考客户端 RequestSignature）。
// 测试向量：1700000000 -> 249000ecf8310060b801007a28e300c1。
func SignatureAt(seconds int64) string {
	value := strconv.FormatInt(seconds, 10)
	var columns [4]strings.Builder
	for i := 0; i < len(value); i++ {
		bits := strconv.FormatInt(int64(value[i]), 2)
		for j := 0; j < 4; j++ {
			idx := 2 + j
			if idx < len(bits) {
				columns[j].WriteByte(bits[idx])
			} else {
				columns[j].WriteByte('0')
			}
		}
	}
	pieces := [4]string{}
	for i := range columns {
		bits := columns[i].String()
		if bits == "" {
			bits = "0"
		}
		v, _ := strconv.ParseInt(bits, 2, 64)
		pieces[i] = fmt.Sprintf("%03x", v)
	}
	sum := md5.Sum([]byte(value))
	h := hex.EncodeToString(sum[:])
	return h[:3] + pieces[0] + h[6:11] + pieces[1] + h[14:19] + pieces[2] + h[22:27] + pieces[3] + h[30:]
}

// FlexInt 兼容上游 JSON 中数字与字符串两种写法（部分字段如 index 为字符串）。
type FlexInt int64

// UnmarshalJSON 解码数字或字符串数字。
func (f *FlexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = FlexInt(v)
		return nil
	}
	fl, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = FlexInt(int64(fl))
	return nil
}

// FlexFloat 兼容上游 JSON 中数字与字符串两种写法。
type FlexFloat float64

// UnmarshalJSON 解码数字或字符串数字。
func (f *FlexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = FlexFloat(v)
	return nil
}

// FlexBool 兼容上游 JSON 中布尔值、数字与字符串（"True"/"False"/"1"）。
type FlexBool bool

// UnmarshalJSON 解码布尔值、数字或字符串布尔。
func (f *FlexBool) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	switch strings.ToLower(s) {
	case "true", "1", "yes":
		*f = true
	case "false", "0", "no", "", "null":
		*f = false
	default:
		return fmt.Errorf("无效的布尔值")
	}
	return nil
}

// FlexString 兼容上游 JSON 中字符串与数字两种写法（如 year）。
type FlexString string

// UnmarshalJSON 解码字符串或数字为字符串。
func (f *FlexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexString(v)
		return nil
	}
	*f = FlexString(s)
	return nil
}

// Card 是列表、搜索与详情共用的影片数据。
type Card struct {
	ID       FlexInt    `json:"id"`
	TypeID   FlexInt    `json:"typeId"`
	TypeID1  FlexInt    `json:"typeId1"`
	Name     string     `json:"name"`
	Pic      string     `json:"pic"`
	PicThumb string     `json:"picThumb"`
	Actor    string     `json:"actor"`
	Director string     `json:"director"`
	Blurb    string     `json:"blurb"`
	Content  string     `json:"content"`
	Remarks  string     `json:"remarks"`
	Score    FlexFloat  `json:"score"`
	Year     FlexString `json:"year"`
	Area     string     `json:"area"`
	Lang     string     `json:"lang"`
	Vip      FlexBool   `json:"vip"`
	Hits     FlexInt    `json:"hits"`
	VodTime  FlexInt    `json:"vodTime"`
}

// Episode 是详情 urls[] 中的一集/一个播放源。
type Episode struct {
	Index FlexInt  `json:"index"`
	Title string   `json:"title"`
	URL   string   `json:"url"`
	Vip   FlexBool `json:"vip"`
	New   FlexBool `json:"new"`
}

// Detail 是 /v1/pub/vod/detail/{id}/true 的 data。
type Detail struct {
	Card
	URLs     []Episode `json:"urls"`
	Favorite FlexBool  `json:"favorite"`
}

// Category 是 /v1/pub/vod/list/type 的分类元数据。
type Category struct {
	TypeID   FlexInt    `json:"typeId"`
	TypeName string     `json:"typeName"`
	Area     []string   `json:"area"`
	Year     []string   `json:"year"`
	Children []Category `json:"children"`
}

// Filter 对应已验证的点播筛选参数顺序：
// true / membership / initial / area / category / type / year / sort / page / pageSize。
type Filter struct {
	Category   int
	Area       string
	Year       string
	Type       int
	Initial    string
	Membership int
	Sort       string
}

// BrowseResult 是筛选列表接口结果。
type BrowseResult struct {
	Items    []Card
	Total    int
	Page     int
	PageSize int
}

// SearchResult 是搜索结果。
type SearchResult struct {
	Items []Card
	Total int
}

// RankingSpec 是清榜单声明对应的上游筛选参数。
type RankingSpec struct {
	ID       string
	Name     string
	Category int
	Sort     string
}

// Rankings 是模块提供的 8 个分类榜单，均来自已验证的点播筛选接口。
var Rankings = []RankingSpec{
	{ID: "movie-hot", Name: "欧乐电影热播", Category: 1, Sort: "hot"},
	{ID: "movie-new", Name: "欧乐电影最新", Category: 1, Sort: "update"},
	{ID: "movie-score", Name: "欧乐电影高分", Category: 1, Sort: "score"},
	{ID: "series-new", Name: "欧乐连续剧最新", Category: 2, Sort: "update"},
	{ID: "variety-new", Name: "欧乐综艺最新", Category: 3, Sort: "update"},
	{ID: "anime-new", Name: "欧乐动漫最新", Category: 4, Sort: "update"},
	{ID: "vip-new", Name: "欧乐 VIP 蓝光", Category: 6, Sort: "update"},
	{ID: "short-new", Name: "欧乐短剧最新", Category: 14, Sort: "update"},
}

// RankingByID 查找榜单参数。
func RankingByID(id string) (RankingSpec, bool) {
	for _, r := range Rankings {
		if r.ID == id {
			return r, true
		}
	}
	return RankingSpec{}, false
}

// RankingIDs 返回全部榜单 ID，供 caps 使用。
func RankingIDs() []string {
	out := make([]string, 0, len(Rankings))
	for _, r := range Rankings {
		out = append(out, r.ID)
	}
	return out
}

// Client 封装欧乐接口请求与图片基址缓存。
type Client struct {
	http    httpx.Client
	baseURL string
	webURL  string
	now     func() time.Time

	mu        sync.Mutex
	imageBase string
	imageExp  time.Time
}

// NewClient 创建欧乐客户端。baseURL 为空时使用 DefaultAPIBase（测试可指向本地夹具）。
func NewClient(httpClient httpx.Client, baseURL string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultAPIBase
	}
	return &Client{
		http:      httpClient,
		baseURL:   baseURL,
		webURL:    DefaultWebBase,
		now:       time.Now,
		imageBase: DefaultImageBase,
	}
}

// SetClock 替换时钟，供离线测试签名使用。
func (c *Client) SetClock(now func() time.Time) {
	c.now = now
}

// endpoint 逐段转义路径，避免搜索词中的 /、?、空格破坏路径。
func (c *Client) endpoint(parts ...string) string {
	escaped := make([]string, len(parts))
	for i, p := range parts {
		escaped[i] = url.PathEscape(p)
	}
	return c.baseURL + "/" + strings.Join(escaped, "/")
}

func (c *Client) headers() map[string]string {
	return map[string]string{
		"User-Agent": UserAgent,
		"Referer":    c.webURL + "/",
		"Accept":     "application/json, text/plain, */*",
	}
}

func (c *Client) get(ctx context.Context, parts ...string) (json.RawMessage, error) {
	u := c.endpoint(parts...)
	u += "?_vv=" + url.QueryEscape(SignatureAt(c.now().Unix()))
	resp, err := c.http.Do(ctx, http.MethodGet, u, c.headers(), nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &UpstreamError{Status: 0}
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, &UpstreamError{Status: resp.Status}
	}
	var env struct {
		Code FlexInt         `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return nil, ErrBadResponse
	}
	if int(env.Code) != 0 {
		return nil, &APIError{Code: int(env.Code)}
	}
	if len(env.Data) == 0 {
		return json.RawMessage("null"), nil
	}
	return env.Data, nil
}

// ImageBase 返回全局配置的图片基址；读取失败时回退默认值。成功缓存 6 小时，失败 1 分钟后重试。
func (c *Client) ImageBase(ctx context.Context) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.imageBase != "" && c.now().Before(c.imageExp) {
		return c.imageBase
	}
	base := DefaultImageBase
	ttl := time.Minute
	data, err := c.get(ctx, "v1", "pub", "index", "data")
	if err == nil {
		var cfg struct {
			ImageBase string `json:"image_base"`
		}
		if json.Unmarshal(data, &cfg) == nil && strings.HasPrefix(cfg.ImageBase, "https://") {
			base = strings.TrimRight(cfg.ImageBase, "/")
			ttl = 6 * time.Hour
		}
	}
	if c.imageBase == "" {
		c.imageBase = DefaultImageBase
	}
	// 默认值本身也可能是有效结果；成功时更新为配置值。
	if base != DefaultImageBase || ttl == 6*time.Hour {
		c.imageBase = base
	}
	c.imageExp = c.now().Add(ttl)
	return c.imageBase
}

// Image 把上游图片路径转换为可抓取的 HTTPS 地址。
func (c *Client) Image(ctx context.Context, path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "https://") {
		return p
	}
	if strings.HasPrefix(p, "http://") {
		return "https://" + strings.TrimPrefix(p, "http://")
	}
	if strings.HasPrefix(p, "//") {
		return "https:" + p
	}
	return strings.TrimRight(c.ImageBase(ctx), "/") + "/" + strings.TrimLeft(p, "/")
}

// Categories 读取点播分类元数据。
func (c *Client) Categories(ctx context.Context) ([]Category, error) {
	data, err := c.get(ctx, "v1", "pub", "vod", "list", "type")
	if err != nil {
		return nil, err
	}
	var cats []Category
	if err := json.Unmarshal(data, &cats); err != nil {
		return nil, ErrBadResponse
	}
	return cats, nil
}

// Browse 按分类与排序筛选点播列表。
func (c *Client) Browse(ctx context.Context, f Filter, page, size int) (BrowseResult, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 48 {
		return BrowseResult{}, ErrBadQuery
	}
	switch f.Sort {
	case "update", "desc", "hot", "score":
	default:
		return BrowseResult{}, ErrBadQuery
	}
	if f.Membership < 1 || f.Membership > 3 {
		return BrowseResult{}, ErrBadQuery
	}
	if f.Initial == "" {
		f.Initial = "0"
	}
	if f.Area == "" {
		f.Area = "0"
	}
	if f.Year == "" {
		f.Year = "0"
	}
	if f.Category <= 0 {
		return BrowseResult{}, ErrBadQuery
	}
	data, err := c.get(ctx,
		"v1", "pub", "vod", "list", "true",
		strconv.Itoa(f.Membership), f.Initial, f.Area, strconv.Itoa(f.Category),
		strconv.Itoa(f.Type), f.Year, f.Sort, strconv.Itoa(page), strconv.Itoa(size),
	)
	if err != nil {
		return BrowseResult{}, err
	}
	var out struct {
		List  []Card  `json:"list"`
		Total FlexInt `json:"total"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return BrowseResult{}, ErrBadResponse
	}
	total := int(out.Total)
	if total < 0 {
		total = len(out.List)
	}
	return BrowseResult{Items: out.List, Total: total, Page: page, PageSize: size}, nil
}

// Search 按标题搜索影片（category=0 表示全部点播分类）。
func (c *Client) Search(ctx context.Context, query string, page, size int) (SearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return SearchResult{}, nil
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 48 {
		size = 20
	}
	data, err := c.get(ctx, "v1", "pub", "index", "search", q, "vod", "0", strconv.Itoa(page), strconv.Itoa(size))
	if err != nil {
		return SearchResult{}, err
	}
	var out struct {
		Total FlexInt `json:"total"`
		Data  []struct {
			Type string `json:"type"`
			List []Card `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return SearchResult{}, ErrBadResponse
	}
	var items []Card
	for _, group := range out.Data {
		if group.Type == "vod" {
			items = append(items, group.List...)
			break
		}
	}
	total := int(out.Total)
	if total < 0 {
		total = len(items)
	}
	return SearchResult{Items: items, Total: total}, nil
}

// Detail 读取影片详情与选集。id 必须为正整数。
func (c *Client) Detail(ctx context.Context, id int64) (*Detail, error) {
	if id <= 0 {
		return nil, ErrNotFound
	}
	data, err := c.get(ctx, "v1", "pub", "vod", "detail", strconv.FormatInt(id, 10), "true")
	if err != nil {
		return nil, err
	}
	var d Detail
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, ErrBadResponse
	}
	if d.ID <= 0 {
		return nil, ErrNotFound
	}
	return &d, nil
}

// NormalizeStreamURL 把上游播放地址规范为 HTTPS。参考客户端记录到部分地址为 http://。
func NormalizeStreamURL(raw string) string {
	u := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(u, "https://"):
		return u
	case strings.HasPrefix(u, "http://"):
		return "https://" + strings.TrimPrefix(u, "http://")
	case strings.HasPrefix(u, "//"):
		return "https:" + u
	default:
		return u
	}
}

// StreamHeaders 是直连媒体 CDN 所需的请求头，与参考播放器一致。
func StreamHeaders() map[string]string {
	return map[string]string{
		"User-Agent": UserAgent,
		"Referer":    DefaultWebBase + "/",
	}
}

// ProbeStream 对播放地址执行轻量有界探测：状态 2xx，HLS 需以 #EXTM3U 开头。
func (c *Client) ProbeStream(ctx context.Context, streamURL string, headers map[string]string) (healthy bool, statusCode int, errMsg string) {
	header := map[string]string{}
	for k, v := range headers {
		header[k] = v
	}
	header["Range"] = "bytes=0-2047"
	resp, err := c.http.Do(ctx, http.MethodGet, streamURL, header, nil)
	if err != nil {
		return false, 0, "媒体地址请求失败"
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return false, resp.Status, fmt.Sprintf("上游返回 HTTP %d", resp.Status)
	}
	if strings.Contains(strings.ToLower(streamURL), ".m3u8") {
		body := strings.TrimSpace(strings.TrimPrefix(string(resp.Body), "\xef\xbb\xbf"))
		if !strings.HasPrefix(body, "#EXTM3U") {
			return false, resp.Status, "上游响应不是有效的 HLS 清单"
		}
	}
	return true, resp.Status, ""
}
