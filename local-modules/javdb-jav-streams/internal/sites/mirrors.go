package sites

import (
	"context"
	"sync"

	"javdbjav/internal/httpx"
)

// mirrorSet 是一组按优先级排序的镜像域名，并记住最近一次成功的镜像（粘性）。
// 粘性只影响尝试顺序，不会让失效的镜像永远被优先：它只是第一个被请求，
// 成功时不请求其他镜像，失败后按顺序切换。
type mirrorSet struct {
	list []string

	mu     sync.Mutex
	sticky string
}

func newMirrorSet(list []string) *mirrorSet { return &mirrorSet{list: list} }

// hosts 返回尝试顺序：粘性镜像优先，其余按配置顺序。
func (m *mirrorSet) hosts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sticky == "" {
		return append([]string(nil), m.list...)
	}
	out := []string{m.sticky}
	for _, h := range m.list {
		if h != m.sticky {
			out = append(out, h)
		}
	}
	return out
}

func (m *mirrorSet) remember(host string) {
	m.mu.Lock()
	m.sticky = host
	m.mu.Unlock()
}

// preferred 返回当前粘性镜像，供测试使用。
func (m *mirrorSet) preferred() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sticky
}

// primary 返回首选镜像，用于构造搜索地址。
func (m *mirrorSet) primary() string { return m.hosts()[0] }

// contains 判断主机是否在镜像列表内（Refresh 据此拒绝任意主机）。
func (m *mirrorSet) contains(pageURL string) bool {
	_, ok := allowedHost(pageURL, m.list)
	return ok
}

// fetch tries a healthy sticky mirror without requesting the others.
func (m *mirrorSet) fetch(ctx context.Context, c httpx.Client, pageURL string, header func(string) map[string]string, validate func(*httpx.Response) bool) (*httpx.Response, string, bool) {
	sawReal := false
	for _, host := range m.hosts() {
		if ctx.Err() != nil {
			return nil, "", !sawReal
		}
		resp, err := c.Do(ctx, "GET", swapHost(pageURL, host), header(host), nil)
		if err != nil || resp == nil {
			continue
		}
		if resp.Status == 429 || resp.Status == 503 {
			return nil, "", true
		}
		if httpx.Blocked(resp) {
			continue
		}
		sawReal = true
		if validate(resp) {
			m.remember(host)
			return resp, host, false
		}
	}
	return nil, "", !sawReal
}
