// Package mirrors 管理站点的有序镜像域名、粘性记忆与按序回退。
package mirrors

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"javsites/pkg/httpx"
)

// Set 是一组按优先级排序的镜像主机，并记住最近一次成功的镜像（粘性）。
type Set struct {
	list   []string
	scheme string

	mu     sync.Mutex
	sticky string
}

// New 创建镜像集合；会过滤无效项并保留原优先级顺序，为空时退回 fallback。
func New(configured, fallback []string) *Set {
	list := Sanitize(configured)
	if len(list) == 0 {
		list = Sanitize(fallback)
	}
	return &Set{list: list, scheme: "https"}
}

// NewWithScheme 供本机离线测试指定 http 协议。
func NewWithScheme(scheme string, hosts []string) *Set {
	s := New(hosts, nil)
	if scheme != "" {
		s.scheme = scheme
	}
	return s
}

// ParseList 将逗号、分号、空格或换行分隔的主机字符串拆分为清洗后的列表。
func ParseList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t'
	})
	return Sanitize(parts)
}

// Sanitize 仅保留纯主机名（允许带端口用于离线测试），拒绝含路径/查询/凭据的输入。
func Sanitize(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range list {
		item := strings.ToLower(strings.TrimSpace(raw))
		if item == "" {
			continue
		}
		if strings.Contains(item, "://") {
			u, err := url.Parse(item)
			if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
				continue
			}
			item = strings.ToLower(u.Host)
		}
		if strings.ContainsAny(item, "/?#@\\ ") {
			continue
		}
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

// Hosts 返回尝试顺序：粘性镜像优先，其余按配置顺序。
func (m *Set) Hosts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sticky == "" {
		return append([]string(nil), m.list...)
	}
	out := make([]string, 0, len(m.list))
	out = append(out, m.sticky)
	for _, h := range m.list {
		if h != m.sticky {
			out = append(out, h)
		}
	}
	return out
}

// Primary 返回当前首选主机。
func (m *Set) Primary() string {
	hosts := m.Hosts()
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

// Preferred 返回粘性镜像（未记住时为空）。
func (m *Set) Preferred() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sticky
}

// Remember 记录最近成功的主机。
func (m *Set) Remember(host string) {
	m.mu.Lock()
	m.sticky = strings.ToLower(host)
	m.mu.Unlock()
}

// Scheme 返回协议（默认 https）。
func (m *Set) Scheme() string {
	if m.scheme == "" {
		return "https"
	}
	return m.scheme
}

// Contains 判断主机是否在允许列表内。
func (m *Set) Contains(host string) bool {
	target := strings.ToLower(strings.TrimSpace(host))
	for _, h := range m.list {
		if h == target {
			return true
		}
	}
	return false
}

// URL 使用指定主机与路径（可带 query）拼出完整地址。
func (m *Set) URL(host, pathWithQuery string) string {
	if !strings.HasPrefix(pathWithQuery, "/") {
		pathWithQuery = "/" + pathWithQuery
	}
	return m.Scheme() + "://" + host + pathWithQuery
}

// Fetch 按顺序尝试镜像；命中 validate 即记住主镜像并返回。
// 返回 blocked=true 表示未拿到任何正常业务响应（受阻、冷却或全部连接失败）。
func (m *Set) Fetch(ctx context.Context, c httpx.Client, pathWithQuery string, header func(host string) map[string]string, validate func(*httpx.Response) bool) (resp *httpx.Response, usedHost string, blocked bool) {
	sawReal := false
	for _, host := range m.Hosts() {
		if ctx.Err() != nil {
			return nil, "", !sawReal
		}
		var hdr map[string]string
		if header != nil {
			hdr = header(host)
		}
		r, err := c.Do(ctx, http.MethodGet, m.URL(host, pathWithQuery), hdr, nil)
		if err != nil || r == nil {
			continue
		}
		if r.Status == http.StatusTooManyRequests || r.Status == http.StatusServiceUnavailable {
			return nil, "", true
		}
		if httpx.Blocked(r) {
			continue
		}
		sawReal = true
		if validate == nil || validate(r) {
			m.Remember(host)
			return r, host, false
		}
		// 明确的 404 等业务响应不需要继续轮询所有镜像
		if r.Status == http.StatusNotFound {
			return r, host, false
		}
	}
	return nil, "", !sawReal
}
