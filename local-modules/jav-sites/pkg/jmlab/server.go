package jmlab

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"javsites/pkg/httpx"
)

const (
	maxReqBodyBytes = 1 << 20
	maxRuntimes     = 8
	actionTimeout   = 9 * time.Second
)

// Runtime 是绑定到某一份不可变模块配置的业务处理器实例。
type Runtime interface {
	Capabilities() Capabilities
	Search(ctx context.Context, req SearchRequest) (SearchResponse, error)
	Detail(ctx context.Context, req DetailRequest) (MediaDetail, error)
	Rankings(ctx context.Context, req RankingsRequest) (RankingsResponse, error)
	Discover(ctx context.Context, req DiscoverRequest) (DiscoverResponse, error)
	Resolve(ctx context.Context, req ResolveRequest) (ResolvedStream, error)
	Probe(ctx context.Context, req ProbeRequest) (ProbeResponse, error)
	Action(ctx context.Context, actionID string, req ActionRequest) (ActionResult, error)
	Close()
}

// RuntimeFactory 根据解码后的配置构造该配置专属的不可变 Runtime 与指纹。
type RuntimeFactory func(rawConfig map[string]any, governor *httpx.Governor, journal *Journal) (fingerprint string, rt Runtime, err error)

type cachedRuntime struct {
	fp   string
	rt   Runtime
	used time.Time
}

// Server 实现 JMlab 外部 HTTP 模块通用路由、Bearer 鉴权与按请求配置隔离。
type Server struct {
	token    string
	factory  RuntimeFactory
	governor *httpx.Governor
	journal  *Journal

	mu       sync.Mutex
	runtimes map[string]*cachedRuntime
}

// NewServer 创建模块 HTTP 服务。
func NewServer(token, dataDir string, factory RuntimeFactory) *Server {
	j := NewJournal(dataDir)
	g := httpx.NewGovernor(j.Record)
	return &Server{
		token:    token,
		factory:  factory,
		governor: g,
		journal:  j,
		runtimes: map[string]*cachedRuntime{},
	}
}

// Governor 返回站点级共享节流器（供测试调节间隔/退避）。
func (s *Server) Governor() *httpx.Governor { return s.governor }

// Journal 返回脱敏日志器。
func (s *Server) Journal() *Journal { return s.journal }

// Close 关闭所有缓存的 Runtime。
func (s *Server) Close() {
	s.mu.Lock()
	all := make([]Runtime, 0, len(s.runtimes))
	for _, entry := range s.runtimes {
		all = append(all, entry.rt)
	}
	s.runtimes = map[string]*cachedRuntime{}
	s.mu.Unlock()
	for _, rt := range all {
		rt.Close()
	}
}

// Handler 返回完整 http.Handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/caps", s.wrap(s.handleCaps))
	mux.HandleFunc("POST /api/v1/search", s.wrap(s.handleSearch))
	mux.HandleFunc("POST /api/v1/detail", s.wrap(s.handleDetail))
	mux.HandleFunc("POST /api/v1/rankings", s.wrap(s.handleRankings))
	mux.HandleFunc("POST /api/v1/stream/discover", s.wrap(s.handleDiscover))
	mux.HandleFunc("POST /api/v1/stream/resolve", s.wrap(s.handleResolve))
	mux.HandleFunc("POST /api/v1/stream/probe", s.wrap(s.handleProbe))
	mux.HandleFunc("POST /api/v1/actions/{id}", s.wrap(s.handleAction))
	return mux
}

func (s *Server) wrap(next func(http.ResponseWriter, *http.Request, Runtime)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r.Header.Get("Authorization")) {
			writeError(w, http.StatusUnauthorized, "未授权的模块请求")
			return
		}
		rawCfg, err := DecodeConfigHeader(r.Header.Get("X-JMlab-Module-Config"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rt, err := s.runtimeFor(rawCfg)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		next(w, r, rt)
	}
}

func (s *Server) authorized(header string) bool {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	got := strings.TrimPrefix(header, prefix)
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *Server) runtimeFor(rawCfg map[string]any) (Runtime, error) {
	// 先按原始配置序列化快速计算候选指纹，命中直接复用，避免每次构造客户端。
	keyBytes, _ := json.Marshal(rawCfg)
	rawKey := string(keyBytes)

	s.mu.Lock()
	if entry, ok := s.runtimes[rawKey]; ok {
		entry.used = time.Now()
		s.mu.Unlock()
		return entry.rt, nil
	}
	s.mu.Unlock()

	fp, rt, err := s.factory(rawCfg, s.governor, s.journal)
	if err != nil {
		return nil, err
	}

	var evicted []Runtime
	s.mu.Lock()
	if existing, ok := s.runtimes[rawKey]; ok {
		existing.used = time.Now()
		s.mu.Unlock()
		rt.Close()
		return existing.rt, nil
	}
	if len(s.runtimes) >= maxRuntimes {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range s.runtimes {
			if oldestKey == "" || v.used.Before(oldestTime) {
				oldestKey, oldestTime = k, v.used
			}
		}
		if oldestKey != "" {
			evicted = append(evicted, s.runtimes[oldestKey].rt)
			delete(s.runtimes, oldestKey)
		}
	}
	s.runtimes[rawKey] = &cachedRuntime{fp: fp, rt: rt, used: time.Now()}
	s.mu.Unlock()

	for _, old := range evicted {
		old.Close()
	}
	return rt, nil
}

func (s *Server) handleCaps(w http.ResponseWriter, _ *http.Request, rt Runtime) {
	writeJSON(w, http.StatusOK, rt.Capabilities())
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req SearchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.Search(r.Context(), req)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if res.Items == nil {
		res.Items = []MediaSummary{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDetail(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req DetailRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.Detail(r.Context(), req)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRankings(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req RankingsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.Rankings(r.Context(), req)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if res.Items == nil {
		res.Items = []MediaSummary{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req DiscoverRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.Discover(r.Context(), req)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	if res.Candidates == nil {
		res.Candidates = []StreamCandidate{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req ResolveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.Resolve(r.Context(), req)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req ProbeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.Probe(r.Context(), req)
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request, rt Runtime) {
	var req ActionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	if id == "logs" {
		writeJSON(w, http.StatusOK, s.journal.Result())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actionTimeout)
	defer cancel()
	res, err := rt.Action(ctx, id, req)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "未声明的操作")
			return
		}
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("请求体为空")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxReqBodyBytes+1))
	if err != nil {
		return errors.New("读取请求失败")
	}
	if len(body) > maxReqBodyBytes {
		return errors.New("请求体过大")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return errors.New("请求 JSON 格式无效")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": message}})
}

func writeUpstreamError(w http.ResponseWriter, err error) {
	var biz *BusinessError
	if errors.As(err, &biz) {
		status := biz.Status
		if status < 400 || status >= 500 || status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests {
			status = http.StatusFailedDependency
		}
		writeError(w, status, biz.Message)
		return
	}
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "未找到对应内容")
	case errors.Is(err, httpx.ErrBlocked):
		writeError(w, http.StatusFailedDependency, "上游站点触发访问限制或处于冷却期，请在模块功能设置检查镜像或上游代理后稍后重试")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "上游站点响应超时，请稍后重试")
	default:
		writeError(w, http.StatusBadGateway, "上游站点暂时不可用，请稍后重试")
	}
}

// RunFromEnv 读取宿主环境变量并在回环地址上启动模块 HTTP 服务。
func RunFromEnv(factory RuntimeFactory) {
	addr := os.Getenv("JMLAB_MODULE_LISTEN_ADDR")
	token := os.Getenv("JMLAB_MODULE_TOKEN")
	if addr == "" || token == "" {
		log.Fatal("缺少 JMLAB_MODULE_LISTEN_ADDR 或 JMLAB_MODULE_TOKEN，该程序应由 JMlab 宿主启动")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		log.Fatalf("监听地址无效：%v", err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		log.Fatalf("监听地址必须是回环地址，收到 %q", host)
	}

	modSrv := NewServer(token, os.Getenv("JMLAB_MODULE_DATA_DIR"), factory)
	defer modSrv.Close()

	srv := &http.Server{
		Addr:              addr,
		Handler:           modSrv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("服务异常退出：%v", err)
	}
}
