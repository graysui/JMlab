// Package javdb 实现 JavDB App API 客户端：签名请求、登录、榜单、详情和封面地址。
//
// 接口形态参考 javdb-cli v0.8.3（MIT）。该 API 没有官方文档，字段类型可能在数字与
// 字符串之间摇摆，业务失败也可能是 HTTP 200 加 success:0，因此解码一律宽容。
package javdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"javdbjav/internal/httpx"
	"javdbjav/internal/jdsign"
)

// 默认的 App 标识，取自 javdb-cli v0.8.3（App 1.9.28）。
const (
	DefaultHost             = "https://apidd.czssdgz.com"
	DefaultAppVersion       = "1.9.28"
	DefaultAppVersionNumber = "10928"
	DefaultUserAgent        = "Dart/3.4 (dart:io)"
)

// ErrAuthRequired 表示需要登录或登录已失效，调用方应提示用户手动重新登录。
var ErrAuthRequired = errors.New("JavDB 登录已失效，请重新登录")

// APIError 是 success:0 的业务错误。
type APIError struct {
	Action  string
	Message string
}

func (e *APIError) Error() string {
	if e.Action == "" && e.Message == "" {
		return "JavDB 接口返回错误"
	}
	return fmt.Sprintf("JavDB 接口返回错误：%s %s", e.Action, e.Message)
}

// 这些 action 表示 bearer token 缺失或失效。
var authActions = map[string]bool{
	"JWTVerificationError": true,
	"Unauthorized":         true,
	"LoginRequired":        true,
	"TokenInvalid":         true,
	"TokenExpired":         true,
}

// Config 是创建客户端所需的不可变配置。
type Config struct {
	Host          string
	Token         string
	ClientID      string
	Salt          string
	UserAgent     string
	AppVersion    string
	AppVersionNum string
	DeviceUUID    string
	Language      string
}

// Client 是线程安全的签名客户端；配置创建后不再改变。
type Client struct {
	cfg    Config
	http   httpx.Client
	signer jdsign.Signer
	now    func() time.Time
}

// New 创建客户端。host 必须是 https 地址（含凭证时宿主也要求如此）。
func New(cfg Config, hc httpx.Client) (*Client, error) {
	cfg.Host = strings.TrimRight(strings.TrimSpace(cfg.Host), "/")
	if cfg.Host == "" {
		cfg.Host = DefaultHost
	}
	parsed, err := url.Parse(cfg.Host)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("JavDB 主机地址无效")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("JavDB 主机地址必须是 http 或 https")
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = DefaultUserAgent
	}
	if cfg.AppVersion == "" {
		cfg.AppVersion = DefaultAppVersion
	}
	if cfg.AppVersionNum == "" {
		cfg.AppVersionNum = DefaultAppVersionNumber
	}
	if cfg.Language == "" {
		cfg.Language = "zh-CN"
	}
	if cfg.DeviceUUID == "" {
		cfg.DeviceUUID = newDeviceUUID()
	}
	return &Client{cfg: cfg, http: hc, signer: jdsign.New(cfg.ClientID, cfg.Salt), now: time.Now}, nil
}

func newDeviceUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "00000000000000000000000000000000"
	}
	return hex.EncodeToString(b)
}

func (c *Client) publicParams() url.Values {
	q := url.Values{}
	q.Set("app_channel", "official")
	q.Set("app_version", c.cfg.AppVersion)
	q.Set("app_version_number", c.cfg.AppVersionNum)
	q.Set("platform", "android")
	q.Set("system_version", "13")
	q.Set("device_model", "Pixel 6")
	q.Set("device_name", "Pixel")
	q.Set("device_uuid", c.cfg.DeviceUUID)
	return q
}

func (c *Client) headers() map[string]string {
	h := map[string]string{
		"jdsignature":     c.signer.Sign(c.now().Unix()),
		"accept-language": c.cfg.Language,
		"connection":      "keep-alive",
		"user-agent":      c.cfg.UserAgent,
	}
	if c.cfg.Token != "" {
		h["authorization"] = "Bearer " + c.cfg.Token
	}
	return h
}

type envelope struct {
	Success any             `json:"success"`
	Action  string          `json:"action"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t == "1" || strings.EqualFold(t, "true")
	case nil:
		return false
	default:
		return true
	}
}

// do 发送一次签名请求并解开 envelope，返回 data。
func (c *Client) do(ctx context.Context, method, path string, extra map[string]string) (json.RawMessage, error) {
	params := c.publicParams()
	for k, v := range extra {
		if v != "" {
			params.Set(k, v)
		}
	}
	target := c.cfg.Host + path
	hdr := c.headers()
	var resp *httpx.Response
	var err error
	switch method {
	case "GET":
		resp, err = c.http.Do(ctx, "GET", target+"?"+params.Encode(), hdr, nil)
	case "POST":
		hdr["content-type"] = "application/x-www-form-urlencoded"
		resp, err = c.http.Do(ctx, "POST", target, hdr, strings.NewReader(params.Encode()))
	default:
		return nil, errors.New("不支持的请求方法")
	}
	if err != nil {
		return nil, fmt.Errorf("JavDB 请求失败：%w", err)
	}
	if resp.Status >= 400 {
		return nil, fmt.Errorf("JavDB 请求失败（HTTP %d）", resp.Status)
	}
	var env envelope
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return nil, errors.New("JavDB 返回了无法识别的内容")
	}
	if !truthy(env.Success) {
		if authActions[env.Action] {
			return nil, ErrAuthRequired
		}
		return nil, &APIError{Action: env.Action, Message: env.Message}
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return json.RawMessage("{}"), nil
	}
	return env.Data, nil
}

// Login 提交用户名密码，返回 token。账号只允许一个会话，调用会使其他登录失效。
func (c *Client) Login(ctx context.Context, username, password string) (string, error) {
	data, err := c.do(ctx, "POST", "/api/v1/sessions", map[string]string{"username": username, "password": password})
	if err != nil {
		return "", err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", errors.New("登录响应无法识别")
	}
	token := rawString(payload["token"])
	if token == "" {
		token = rawString(payload["access_token"])
	}
	if token == "" {
		return "", errors.New("登录成功但响应中没有 token")
	}
	return token, nil
}

// Startup 返回 /api/v1/startup 的 data，用于读取封面前缀等动态配置。
func (c *Client) Startup(ctx context.Context) (map[string]json.RawMessage, error) {
	data, err := c.do(ctx, "GET", "/api/v1/startup", nil)
	if err != nil {
		return nil, err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, errors.New("启动信息无法识别")
	}
	return payload, nil
}

// Movie 是榜单或详情中的一条影片，字段按需宽容读取。
type Movie map[string]any

// Str 读取字符串字段，数字会被格式化，缺失返回空串。
func (m Movie) Str(keys ...string) string {
	for _, k := range keys {
		if s := anyString(m[k]); s != "" {
			return s
		}
	}
	return ""
}

// Float 读取数字字段，字符串会尝试解析。
func (m Movie) Float(key string) (float64, bool) {
	switch v := m[key].(type) {
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

// Objects 读取对象数组，非对象元素被丢弃。
func (m Movie) Objects(key string) []map[string]any {
	arr, _ := m[key].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if obj, ok := item.(map[string]any); ok {
			out = append(out, obj)
		}
	}
	return out
}

func anyString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	}
	return ""
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

func decodeMovies(data json.RawMessage) ([]Movie, error) {
	var payload struct {
		Movies []json.RawMessage `json:"movies"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, errors.New("榜单响应无法识别")
	}
	out := make([]Movie, 0, len(payload.Movies))
	for _, raw := range payload.Movies {
		var m Movie
		if json.Unmarshal(raw, &m) == nil && m != nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// Zone 把榜单分区映射到 App 的数字值。本模块只做有码。
const ZoneCensored = "0"

// Rankings 读取日、周、月榜（period 为 daily|weekly|monthly）。该接口一次返回约 60 条，没有分页。
func (c *Client) Rankings(ctx context.Context, period string) ([]Movie, error) {
	switch period {
	case "daily", "weekly", "monthly":
	default:
		return nil, errors.New("不支持的榜单周期")
	}
	data, err := c.do(ctx, "GET", "/api/v1/rankings", map[string]string{"type": ZoneCensored, "period": period})
	if err != nil {
		return nil, err
	}
	return decodeMovies(data)
}

// Top250 读取 Top250 的一页，需要登录。
func (c *Client) Top250(ctx context.Context, page, limit int) ([]Movie, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 25
	}
	data, err := c.do(ctx, "GET", "/api/v1/movies/top", map[string]string{
		"type": "all", "type_value": "all",
		"start_rank": "1", "page": strconv.Itoa(page), "limit": strconv.Itoa(limit),
		"ignore_watched": "false",
	})
	if err != nil {
		return nil, err
	}
	return decodeMovies(data)
}

// Detail 读取影片详情。id 是 JavDB 内部 ID。
func (c *Client) Detail(ctx context.Context, id string) (Movie, error) {
	if id == "" || strings.ContainsAny(id, "/?#\\") {
		return nil, errors.New("影片 ID 无效")
	}
	data, err := c.do(ctx, "GET", "/api/v4/movies/"+url.PathEscape(id), map[string]string{"from_rankings": "false"})
	if err != nil {
		return nil, err
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, errors.New("详情响应无法识别")
	}
	raw := payload["movie"]
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("详情响应中没有影片")
	}
	var movie Movie
	if err := json.Unmarshal(raw, &movie); err != nil || movie == nil {
		return nil, errors.New("详情响应无法识别")
	}
	return movie, nil
}

// Search 按关键词搜索影片（用于手动添加内容）。
func (c *Client) Search(ctx context.Context, query string, page, limit int) ([]Movie, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 50 {
		limit = 20
	}
	data, err := c.do(ctx, "GET", "/api/v2/search", map[string]string{
		"q": query, "type": "movie", "page": strconv.Itoa(page), "limit": strconv.Itoa(limit),
	})
	if err != nil {
		return nil, err
	}
	return decodeMovies(data)
}
