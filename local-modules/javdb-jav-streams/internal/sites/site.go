// Package sites 实现 Jable、MissAV 的搜索与取流。
//
// 取流规则参考 UAV-Downloader（Python）源码，未在真实站点复核；站点改版或 Cloudflare
// 策略变化后可能失效。所有解析都是对 HTML 的字符串处理，不执行远程 JS。
package sites

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"javdbjav/internal/httpx"
)

// Result 是一个站点对某个番号的命中结果。
type Result struct {
	Site        string // "jable" 或 "missav"
	PageURL     string // 站点视频页地址，resolve 时用它重新取流
	Code        string // 归一后的番号
	ChineseSub  bool   // 有可信的中字证据
	StreamURL   string // m3u8 地址
	Headers     map[string]string
	Host        string // 实际命中的镜像域名
	CoverURL    string
	TitleOnPage string
}

// 错误分类，调用方据此决定“不显示”还是“报告原因”。
var (
	ErrNotFound = errors.New("站点没有这个番号")
	ErrParse    = errors.New("页面解析失败（可能是版面改版）")
)

// Site 是一个视频站点。
type Site interface {
	Name() string
	// Lookup 按番号搜索并取流；chineseOnly 为 true 时只接受带可信中字证据的版本。
	Lookup(ctx context.Context, normalizedCode string) (*Result, error)
	// Refresh 用已保存的页面地址重新取流（不再搜索）。
	Refresh(ctx context.Context, pageURL string) (*Result, error)
}

// Config 是站点公共配置。
type Config struct {
	Client  httpx.Client
	Mirrors []string // 按优先级排序的镜像域名，为空则用默认
}

var (
	ogTitleRe = regexp.MustCompile(`og:title"\s+content="([^"]+)"`)
	ogImageRe = regexp.MustCompile(`og:image"\s+content="([^"]+)"`)
	m3u8Re    = regexp.MustCompile(`https://[^\s"'\\]+\.m3u8`)
)

// cleanHost 校验镜像域名：只允许主机名（可带端口），拒绝路径、账号等。
func cleanHost(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	raw = strings.TrimRight(raw, "/")
	if raw == "" || strings.ContainsAny(raw, "/?#@\\ ") {
		return "", false
	}
	u, err := url.Parse("https://" + raw)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	return raw, true
}

// mirrorsOrDefault 清洗用户配置的镜像，不合法的丢弃；全部不合法时用默认值。
func mirrorsOrDefault(custom, defaults []string) []string {
	var out []string
	for _, raw := range custom {
		if host, ok := cleanHost(raw); ok {
			out = append(out, host)
		}
	}
	if len(out) == 0 {
		return defaults
	}
	return out
}

// allowedHost 判断页面地址的主机是否在镜像列表内，防止 Refresh 被引到任意地址（SSRF）。
func allowedHost(pageURL string, mirrors []string) (string, bool) {
	u, err := url.Parse(pageURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return "", false
	}
	for _, m := range mirrors {
		if strings.EqualFold(u.Host, m) {
			return u.Host, true
		}
	}
	return "", false
}

func swapHost(pageURL, host string) string {
	u, err := url.Parse(pageURL)
	if err != nil {
		return pageURL
	}
	u.Host = host
	return u.String()
}
