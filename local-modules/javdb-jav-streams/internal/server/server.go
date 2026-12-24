// Package server 把 JavDB 客户端、Jable/MissAV 适配器接到 JMlab 的模块 HTTP 契约上。
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"javdbjav/internal/httpx"
	"javdbjav/internal/javdb"
	"javdbjav/internal/sites"
)

const (
	maxRequestBody = 1 << 20
	// 宿主单次调用上限 2 秒；信息接口留出余量。
	metaBudget = 8 * time.Second
	// 动作上限 10 秒。
	actionBudget = 9 * time.Second
)

// runtime 是由一份配置构造出的一组不可变依赖。配置变化时整体重建，不就地修改。
type runtime struct {
	meta    *Meta
	streams *Streams
	api     API
	cfg     Config
	fp      string
}

// Server 是模块 HTTP 服务。它不持有任何请求配置：每个请求解码自己的配置，
// 并按配置指纹取用或创建对应的 runtime，因此一个宿主的配置不会污染另一个，
// 旧请求也不会覆盖新实例的结果。
type Server struct {
	token    string
	journal  *Journal
	governor *httpx.Governor

	mu       sync.Mutex
	runtimes map[string]*runtime

	// newRuntime 可在测试中替换。
	newRuntime func(Config) (*runtime, error)
}

// New 创建服务。token 是宿主分配的连接令牌，所有请求都必须带它。
func New(token string) *Server {
	return NewWithDataDir(token, "")
}
func NewWithDataDir(token, dir string) *Server {
	j := NewJournal(dir)
	s := &Server{token: token, journal: j, governor: httpx.NewGovernor(j.Record), runtimes: map[string]*runtime{}}
	s.newRuntime = func(cfg Config) (*runtime, error) { return buildRuntimeWith(cfg, s.governor, s.journal) }
	return s
}

func buildRuntime(cfg Config) (*runtime, error) {
	return buildRuntimeWith(cfg, httpx.NewGovernor(nil), nil)
}
func buildRuntimeWith(cfg Config, g *httpx.Governor, j *Journal) (*runtime, error) {
	apiHTTP, err := httpx.New(httpx.Options{Proxy: cfg.UpstreamProxy, Timeout: 8 * time.Second})
	if err != nil {
		return nil, err
	}
	api, err := javdb.New(javdb.Config{
		Host: cfg.JavdbHost, Token: cfg.SessionToken, ClientID: cfg.SignClientID, Salt: cfg.SignSalt,
		UserAgent: cfg.UserAgent, AppVersion: cfg.AppVersion,
	}, g.Wrap("javdb", apiHTTP))
	if err != nil {
		return nil, err
	}
	browser, err := httpx.New(httpx.Options{Proxy: cfg.UpstreamProxy, Timeout: 6 * time.Second, Browser: true})
	if err != nil {
		return nil, err
	}
	list := []sites.Site{
		sites.NewJable(sites.Config{Client: g.Wrap("jable", browser), Mirrors: splitMirrors(cfg.JableMirror)}),
		sites.NewMissAV(sites.Config{Client: g.Wrap("missav", browser), Mirrors: splitMirrors(cfg.MissAVMirror)}),
	}
	streams := NewStreams(list, cfg.StreamTTL)
	streams.journal = j
	return &runtime{meta: NewMeta(api, streams), streams: streams, api: api, cfg: cfg, fp: cfg.Fingerprint()}, nil
}

// runtimeFor 按配置指纹取用 runtime。最多保留少量实例，超出时丢弃最旧的。
func (s *Server) runtimeFor(cfg Config) (*runtime, error) {
	fp := cfg.Fingerprint()
	s.mu.Lock()
	defer s.mu.Unlock()
	if rt, ok := s.runtimes[fp]; ok {
		return rt, nil
	}
	rt, err := s.newRuntime(cfg)
	if err != nil {
		return nil, err
	}
	if len(s.runtimes) >= 4 {
		for _, old := range s.runtimes {
			if old.streams != nil && old.streams.stop != nil {
				old.streams.stop()
			}
		}
		s.runtimes = map[string]*runtime{}
	}
	s.runtimes[fp] = rt
	return rt, nil
}

// Handler 返回带认证的路由。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/caps", s.caps)
	mux.HandleFunc("POST /api/v1/search", s.with(s.search))
	mux.HandleFunc("POST /api/v1/detail", s.with(s.detail))
	mux.HandleFunc("POST /api/v1/rankings", s.with(s.rankings))
	mux.HandleFunc("POST /api/v1/stream/discover", s.with(s.discover))
	mux.HandleFunc("POST /api/v1/stream/resolve", s.with(s.resolve))
	mux.HandleFunc("POST /api/v1/stream/probe", s.with(s.probe))
	mux.HandleFunc("POST /api/v1/actions/{id}", s.with(s.action))
	return s.authenticate(mux)
}

// authenticate 校验 Bearer。X-JMlab-Module-ID 只是标识，不能代替认证。
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if s.token == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") ||
			subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			writeError(w, http.StatusUnauthorized, "未授权")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
		next.ServeHTTP(w, r)
	})
}

type handler func(w http.ResponseWriter, r *http.Request, rt *runtime)

// with 解码本次请求的配置并取用对应的 runtime。
func (s *Server) with(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := ParseConfig(r.Header.Get("X-JMlab-Module-Config"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rt, err := s.runtimeFor(cfg)
		if err != nil {
			writeError(w, http.StatusBadRequest, "模块配置无效："+err.Error())
			return
		}
		h(w, r, rt)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeError 返回非 2xx 与统一结构，不让宿主把错误误判为成功。
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": message}})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return errors.New("请求内容无效")
	}
	return nil
}

// upstreamStatus 把上游错误映射成 HTTP 状态：登录失效 401/403 会被宿主当作模块令牌问题，
// 5xx 连续失败也会触发宿主连接熔断暂停整个模块，所以上游登录失效返回 424 Failed Dependency
// 并附可读中文说明，既保留明确原因又不会中断模块运行。
func upstreamStatus(err error) (int, string) {
	switch {
	case errors.Is(err, javdb.ErrAuthRequired):
		return http.StatusFailedDependency, "JavDB 需要登录或登录已失效，请在模块「功能设置」填写账号密码并点击「登录 JavDB」重新登录"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "上游请求超时"
	case errors.Is(err, context.Canceled):
		return http.StatusGatewayTimeout, "请求已取消"
	case errors.Is(err, httpx.ErrBlocked):
		return http.StatusBadGateway, "站点拒绝访问（可能被 Cloudflare 拦截）"
	}
	var apiErr *javdb.APIError
	if errors.As(err, &apiErr) {
		return http.StatusBadGateway, apiErr.Error()
	}
	return http.StatusBadGateway, safeText(err)
}

// ---- caps ----

type capsResponse struct {
	SupportsStreams       bool     `json:"supportsStreams"`
	SupportedTypes        []string `json:"supportedTypes"`
	SupportsSearch        bool     `json:"supportsSearch"`
	SupportsRankings      bool     `json:"supportsRankings"`
	AvailableRankingTypes []string `json:"availableRankingTypes"`
}

// caps 不依赖配置，也不访问上游：预检时宿主不带业务配置。认证由 Handler 统一处理。
func (s *Server) caps(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, capsResponse{
		SupportsStreams:       true,
		SupportedTypes:        []string{"movie"},
		SupportsSearch:        true,
		SupportsRankings:      true,
		AvailableRankingTypes: []string{RankCensored, RankTop250},
	})
}

// ---- metadata ----

type mediaSummary struct {
	SourceURL     string            `json:"sourceUrl,omitempty"`
	Rank          int               `json:"rank,omitempty"`
	SourceID      string            `json:"sourceId"`
	Title         string            `json:"title"`
	OriginalTitle string            `json:"originalTitle,omitempty"`
	ReleaseDate   string            `json:"releaseDate,omitempty"`
	PosterURL     string            `json:"posterUrl,omitempty"`
	ItemType      string            `json:"itemType"`
	ProviderIDs   map[string]string `json:"providerIds,omitempty"`
}

func toSummary(s Summary) mediaSummary {
	out := mediaSummary{
		SourceID: s.SourceID, Title: s.Title, OriginalTitle: s.OriginalTitle, ReleaseDate: s.ReleaseDate,
		PosterURL: s.PosterURL, ItemType: "movie", Rank: s.Rank, SourceURL: s.SourceURL,
	}
	if s.Code != "" {
		out.ProviderIDs = map[string]string{"code": s.Code}
	}
	return out
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		Query    string `json:"query"`
		Page     int    `json:"page"`
		PageSize int    `json:"pageSize"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Page < 1 {
		req.Page = 1
	}
	if req.PageSize < 1 || req.PageSize > 50 {
		req.PageSize = 20
	}
	ctx, cancel := context.WithTimeout(r.Context(), metaBudget)
	defer cancel()
	items, total, err := rt.meta.Search(ctx, req.Query, req.Page, req.PageSize)
	if err != nil {
		status, msg := upstreamStatus(err)
		writeError(w, status, msg)
		return
	}
	out := make([]mediaSummary, 0, len(items))
	for _, it := range items {
		out = append(out, toSummary(it))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total})
}

type mediaImage struct {
	Label    string `json:"label,omitempty"`
	Type     string `json:"type"`
	URL      string `json:"url"`
	Priority int    `json:"priority,omitempty"`
}

type entityRelation struct {
	SourceID  string `json:"sourceId,omitempty"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	AvatarURL string `json:"avatarUrl,omitempty"`
}

type mediaDetail struct {
	SourceURL       string            `json:"sourceUrl,omitempty"`
	SourceID        string            `json:"sourceId"`
	ItemType        string            `json:"itemType"`
	Title           string            `json:"title"`
	OriginalTitle   string            `json:"originalTitle,omitempty"`
	Overview        string            `json:"overview,omitempty"`
	ReleaseDate     string            `json:"releaseDate,omitempty"`
	ProductionYear  *int              `json:"productionYear,omitempty"`
	RuntimeSeconds  *int              `json:"runtimeSeconds,omitempty"`
	Rating          *float64          `json:"rating,omitempty"`
	RatingCount     int               `json:"ratingCount,omitempty"`
	IsAdult         bool              `json:"isAdult"`
	Entities        []entityRelation  `json:"entities,omitempty"`
	Images          []mediaImage      `json:"images,omitempty"`
	ProviderIDs     map[string]string `json:"providerIds,omitempty"`
	ExtraAttributes map[string]any    `json:"extraAttributes,omitempty"`
}

func toDetail(d javdb.Detail) mediaDetail {
	out := mediaDetail{
		SourceID: d.SourceID, ItemType: "movie", Title: d.Title, OriginalTitle: d.OriginalTitle,
		Overview: d.Overview, ReleaseDate: d.ReleaseDate, ProductionYear: d.Year, RuntimeSeconds: d.RuntimeSeconds,
		Rating: d.Rating, RatingCount: d.RatingCount, IsAdult: true, ExtraAttributes: d.Extra, SourceURL: d.SourceURL,
	}
	if d.Code != "" {
		out.ProviderIDs = map[string]string{"code": d.Code}
	}
	for _, e := range d.Entities {
		out.Entities = append(out.Entities, entityRelation{SourceID: e.SourceID, Name: e.Name, Role: e.Role, AvatarURL: e.AvatarURL})
	}
	for i, u := range d.Covers {
		out.Images = append(out.Images, mediaImage{Type: "poster", URL: u, Priority: i + 1})
	}
	return out
}

func (s *Server) detail(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		SourceID    string            `json:"sourceId"`
		ProviderIDs map[string]string `json:"providerIds"`
	}
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.SourceID) == "" {
		writeError(w, http.StatusBadRequest, "请求内容无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metaBudget)
	defer cancel()
	d, err := rt.meta.Detail(ctx, req.SourceID)
	if err != nil {
		status, msg := upstreamStatus(err)
		writeError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, toDetail(d))
}

func (s *Server) rankings(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		RankingType string `json:"rankingType"`
		Period      string `json:"period"`
		Page        int    `json:"page"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), metaBudget)
	defer cancel()
	items, err := rt.meta.Ranking(ctx, req.RankingType, req.Period, req.Page)
	if err != nil {
		status, msg := upstreamStatus(err)
		if strings.HasPrefix(err.Error(), "不支持的") {
			status, msg = http.StatusBadRequest, err.Error()
		}
		writeError(w, status, msg)
		return
	}
	out := make([]mediaSummary, 0, len(items))
	for _, it := range items {
		out = append(out, toSummary(it))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rankingType": req.RankingType, "period": req.Period,
		"observedAt": time.Now().UTC().Format(time.RFC3339), "items": out,
	})
}
