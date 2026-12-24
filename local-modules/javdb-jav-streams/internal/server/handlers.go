package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"javdbjav/internal/httpx"
	"javdbjav/internal/javdb"
)

// ---- stream ----

type streamCandidate struct {
	Language         string `json:"language,omitempty"`
	CandidateID      string `json:"candidateId"`
	Label            string `json:"label"`
	Protocol         string `json:"protocol"`
	Quality          string `json:"quality,omitempty"`
	IsPreview        bool   `json:"isPreview"`
	EncryptedPayload string `json:"encryptedPayload,omitempty"`
}

// discover only returns verified candidates; pending asks compatible hosts to retry.
func (s *Server) discover(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		Title       string            `json:"title"`
		ProviderIDs map[string]string `json:"providerIds"`
		Extra       map[string]any    `json:"extra"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pending := false
	candidates := []streamCandidate{} // 必须是 [] 而不是 null，空结果不是错误
	if number := discoverCode(req.ProviderIDs, req.Extra, req.Title); number != "" {
  rt.streams.Discover(r.Context(),number)
  var snapshot []Candidate;snapshot,pending=rt.streams.Snapshot(number)
		for _, c := range snapshot {
			candidates = append(candidates, streamCandidate{
				CandidateID: c.ID, Label: c.Label, Protocol: "hls", Language: c.Language, EncryptedPayload: c.Payload,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": candidates, "pending": pending, "retryAfterMs": 3000})
}

// discoverCode 取番号：优先 providerIds.code，其次 extra，最后才从标题提取。
func discoverCode(ids map[string]string, extra map[string]any, title string) string {
	if v := strings.TrimSpace(ids["code"]); v != "" {
		return v
	}
	if v, ok := extra["code"].(string); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return title
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		CandidateID      string `json:"candidateId"`
		EncryptedPayload string `json:"encryptedPayload"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := rt.streams.Resolve(r.Context(), req.CandidateID, req.EncryptedPayload)
	if err != nil {
		status, msg := upstreamStatus(err)
		writeError(w, status, msg)
		return
	}
	body := map[string]any{
		"streamUrl": res.StreamURL,
		"protocol":  "hls",
		"expiresAt": res.ExpiresAt.UTC().Format(time.RFC3339),
	}
	if len(res.Headers) > 0 {
		body["requiredHeaders"] = res.Headers
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) probe(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		CandidateID      string `json:"candidateId"`
		EncryptedPayload string `json:"encryptedPayload"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	start := time.Now()
	healthy, status, errText := rt.streams.Probe(r.Context(), req.CandidateID, req.EncryptedPayload)
	writeJSON(w, http.StatusOK, map[string]any{
		"healthy": healthy, "statusCode": status, "durationMs": time.Since(start).Milliseconds(), "error": errText,
	})
}

// ---- actions ----

type actionResult struct {
	Message     string           `json:"message,omitempty"`
	Values      map[string]any   `json:"values,omitempty"`
	Items       []map[string]any `json:"items,omitempty"`
	ConfigPatch map[string]any   `json:"configPatch,omitempty"`
}

// action 处理管理操作。登录和检查连接都用本次请求的配置，不依赖 runtime 里缓存的客户端：
// 用户名和密码不在配置指纹里，保存后不会触发 runtime 重建。
func (s *Server) action(w http.ResponseWriter, r *http.Request, rt *runtime) {
	var req struct {
		Input map[string]any `json:"input"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actionBudget)
	defer cancel()
	cfg, err := ParseConfig(r.Header.Get("X-JMlab-Module-Config"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch r.PathValue("id") {
	case "login":
		login, err := s.newLoginClient(cfg)
		if err != nil {
			writeJSON(w, http.StatusOK, actionResult{Message: "连接设置无效：" + err.Error(), Values: map[string]any{"status": "配置错误"}})
			return
		}
		writeJSON(w, http.StatusOK, doLogin(ctx, cfg, login))
	case "logs":
		writeJSON(w, http.StatusOK, s.journal.Result())
	case "check":
		writeJSON(w, http.StatusOK, doCheck(ctx, cfg, rt.api, rt.streams))
	default:
		writeError(w, http.StatusNotFound, "未声明的操作")
	}
}

// Loginer 是登录所需的最小接口。
type Loginer interface {
	Login(ctx context.Context, username, password string) (string, error)
}

// newLoginClient 用本次请求的配置构造登录客户端。登录不复用 runtime 里的客户端：
// 用户名和密码不在配置指纹里，保存后不会触发 runtime 重建。
func (s *Server) newLoginClient(cfg Config) (Loginer, error) {
	hc, err := httpx.New(httpx.Options{Proxy: cfg.UpstreamProxy, Timeout: 8 * time.Second})
	if err != nil {
		return nil, err
	}
	return javdb.New(javdb.Config{Host: cfg.JavdbHost, ClientID: cfg.SignClientID, Salt: cfg.SignSalt, UserAgent: cfg.UserAgent, AppVersion: cfg.AppVersion}, s.governor.Wrap("javdb", hc))
}

// doLogin 用配置里的用户名和密码登录，成功后通过 configPatch 把 token 交给宿主保存。
// 失败时只返回可读原因，错误文本不含密码。
func doLogin(ctx context.Context, cfg Config, client Loginer) actionResult {
	if cfg.Username == "" || cfg.Password == "" {
		return actionResult{Message: "请先在模块设置中填写 JavDB 用户名和密码并保存，再登录", Values: map[string]any{"status": "未配置账号"}}
	}
	token, err := client.Login(ctx, cfg.Username, cfg.Password)
	if err != nil {
		_, msg := upstreamStatus(err)
		if errors.Is(err, javdb.ErrAuthRequired) {
			msg = "登录失败，请检查用户名和密码"
		}
		return actionResult{Message: "登录失败：" + msg, Values: map[string]any{"status": "登录失败"}}
	}
	return actionResult{
		Message:     "登录成功。注意：JavDB 账号同一时间只允许一个会话，手机 App 可能被挤下线",
		Values:      map[string]any{"status": "已登录"},
		ConfigPatch: map[string]any{"sessionToken": token},
	}
}

// doCheck 检查 JavDB 主机与签名、登录状态、两站连通性。只读，不修改配置。
func doCheck(ctx context.Context, cfg Config, api API, streams *Streams) actionResult {
	rows := []map[string]any{}
	add := func(name, status, detail string) {
		rows = append(rows, map[string]any{"item": name, "status": status, "detail": detail})
	}

	if _, err := api.Startup(ctx); err != nil {
		_, msg := upstreamStatus(err)
		add("JavDB 主机与签名", "异常", msg)
	} else {
		add("JavDB 主机与签名", "正常", "")
	}

	switch {
	case cfg.SessionToken == "":
		if _, err := api.Rankings(ctx, "daily"); errors.Is(err, javdb.ErrAuthRequired) {
			add("JavDB 登录", "需要登录", "当前 JavDB 接口的日、周、月榜与 Top250 均需要登录；请在上方填写用户名和密码后点击「登录 JavDB」")
		} else {
			add("JavDB 登录", "未登录", "Top250 需要登录；日、周、月榜不受影响")
		}
	default:
		if _, err := api.Top250(ctx, 1, 1); err != nil {
			if errors.Is(err, javdb.ErrAuthRequired) {
				add("JavDB 登录", "已失效", "请重新登录（不会自动重登，避免挤掉手机 App）")
			} else {
				_, msg := upstreamStatus(err)
				add("JavDB 登录", "无法确认", msg)
			}
		} else {
			add("JavDB 登录", "有效", "")
		}
	}

	for _, probe := range []struct{ name, label string }{{"jable", "Jable"}, {"missav", "MissAV"}} {
		site := streams.siteByName(probe.name)
		if site == nil {
			continue
		}
		// 用一个固定的页面请求检测连通性：对不存在的番号搜索，被拦截会得到 ErrBlocked，
		// “没有这个番号”说明站点可达。
		_, err := site.Lookup(ctx, "abc-001")
		switch {
		case err == nil, errors.Is(err, errNotFound()):
			add(probe.label, "可访问", "")
		case errors.Is(err, httpx.ErrBlocked):
			add(probe.label, "被拦截", "站点拒绝访问（可能是 Cloudflare 或 IP 信誉），可尝试镜像域名或代理")
		default:
			add(probe.label, "异常", safeText(err))
		}
	}

	healthy := true
	for _, row := range rows {
		if row["status"] != "正常" && row["status"] != "可访问" && row["status"] != "有效" && row["status"] != "未登录" {
			healthy = false
		}
	}
	msg := "连接检查完成"
	if !healthy {
		msg = "连接检查发现问题，请查看下表"
	}
	return actionResult{Message: msg, Items: rows}
}
