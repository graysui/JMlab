// Package httpx 提供模块访问上游站点的 HTTP 客户端。
//
// 两类客户端：
//   - API：普通 net/http，用于 JavDB App API（不受 Cloudflare 影响）。
//   - Browser：utls 模拟 Chrome TLS 指纹，用于 Jable、MissAV。
//
// 二者都支持可选 HTTP/SOCKS 代理、响应大小上限和 context 取消。
package httpx

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/proxy"
)

const (
	// MaxBody 是单个上游响应的读取上限。
	MaxBody = 4 << 20
	// ChromeUA 与 UAV-Downloader 使用的桌面 Chrome 标识一致。
	ChromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// ErrBlocked 表示站点返回了 Cloudflare 拦截或限流页面。
var ErrBlocked = errors.New("站点拒绝访问（可能被 Cloudflare 拦截或限流）")

// Response 是已读取完毕的上游响应。
type Response struct {
	Status int
	Body   []byte
	URL    string
	Header http.Header
}

// Client 抽象一次 GET/POST，便于测试时替换为假站点。
type Client interface {
	Do(ctx context.Context, method, rawURL string, header map[string]string, body io.Reader) (*Response, error)
}

// Options 描述客户端构造参数。
type Options struct {
	// Proxy 为空表示直连；支持 http、https、socks5、socks5h。
	Proxy string
	// Timeout 为单次请求的整体上限。
	Timeout time.Duration
	// Browser 为 true 时使用 utls Chrome 指纹。
	Browser bool
}

type client struct {
	http *http.Client
}

// New 创建客户端。Proxy 无法解析时返回错误，不静默直连。
func New(opts Options) (Client, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	dialer, err := newDialer(opts.Proxy)
	if err != nil {
		return nil, err
	}
	// 代理统一由 dialer 处理（HTTP CONNECT 或 SOCKS5），不使用环境代理。
	transport := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: opts.Timeout,
		ForceAttemptHTTP2:     false,
		DialContext:           dialer.DialContext,
	}
	if opts.Browser {
		transport.DialTLSContext = chromeDialTLS(dialer)
	} else {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &client{http: &http.Client{
		Transport: transport,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			if req.URL.Scheme != "https" {
				return errors.New("拒绝降级到非 HTTPS 的重定向")
			}
			return nil
		},
	}}, nil
}

func (c *client) Do(ctx context.Context, method, rawURL string, header map[string]string, body io.Reader) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	for key, value := range header {
		req.Header.Set(key, value)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBody {
		return nil, fmt.Errorf("上游响应超过 %d 字节上限", MaxBody)
	}
	return &Response{Status: resp.StatusCode, Body: data, URL: resp.Request.URL.String(), Header: resp.Header}, nil
}

// Blocked 判断响应是否是 Cloudflare 拦截或限流页面。
func Blocked(r *Response) bool {
	if r == nil {
		return false
	}
	switch r.Status {
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return true
	}
	head := r.Body
	if len(head) > 4096 {
		head = head[:4096]
	}
	text := strings.ToLower(string(head))
	return strings.Contains(text, "just a moment") || strings.Contains(text, "cf-challenge")
}

type contextDialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

func basicAuth(user, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
}

func newDialer(rawProxy string) (contextDialer, error) {
	base := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	if rawProxy == "" {
		return base, nil
	}
	parsed, err := url.Parse(rawProxy)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("代理地址无效")
	}
	switch parsed.Scheme {
	case "http", "https":
		return &connectDialer{proxy: parsed, base: base}, nil
	case "socks5", "socks5h":
		d, err := proxy.FromURL(parsed, base)
		if err != nil {
			return nil, fmt.Errorf("代理地址无效")
		}
		if cd, ok := d.(contextDialer); ok {
			return cd, nil
		}
		return &wrapDialer{d: d}, nil
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q", parsed.Scheme)
	}
}

type wrapDialer struct{ d proxy.Dialer }

func (w *wrapDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	type result struct {
		c   net.Conn
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := w.d.Dial(network, addr)
		ch <- result{c, err}
	}()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.c != nil {
				r.c.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// connectDialer 通过 HTTP CONNECT 隧道拨号，供 utls 路径使用。
type connectDialer struct {
	proxy *url.URL
	base  *net.Dialer
}

func (d *connectDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := d.base.DialContext(ctx, "tcp", d.proxy.Host)
	if err != nil {
		return nil, err
	}
	req := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if d.proxy.User != nil {
		password, _ := d.proxy.User.Password()
		req += "Proxy-Authorization: Basic " + basicAuth(d.proxy.User.Username(), password) + "\r\n"
	}
	req += "\r\n"
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if _, err := io.WriteString(conn, req); err != nil {
		conn.Close()
		return nil, err
	}
	buf := make([]byte, 0, 256)
	one := make([]byte, 1)
	for !strings.HasSuffix(string(buf), "\r\n\r\n") {
		if len(buf) > 4096 {
			conn.Close()
			return nil, errors.New("代理响应过长")
		}
		if _, err := conn.Read(one); err != nil {
			conn.Close()
			return nil, err
		}
		buf = append(buf, one[0])
	}
	if !strings.HasPrefix(string(buf), "HTTP/1.1 200") && !strings.HasPrefix(string(buf), "HTTP/1.0 200") {
		conn.Close()
		return nil, errors.New("代理拒绝建立隧道")
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// chromeDialTLS 返回使用 Chrome 指纹的 TLS 拨号函数。
// 只协商 HTTP/1.1，避免 net/http 与 utls 的 h2 协商不一致。
func chromeDialTLS(dialer contextDialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	spec := utls.HelloChrome_Auto
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		raw, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			raw.Close()
			return nil, err
		}
		conn := utls.UClient(raw, &utls.Config{ServerName: host}, spec)
		// Chrome 预设会在 ClientHello 里声明 h2，并覆盖 Config.NextProtos；服务器于是协商
		// 成 HTTP/2，而这里的 net/http 按 HTTP/1.1 读取，会看到二进制帧并报 malformed
		// HTTP response。先生成预设，再只改 ALPN 扩展为 http/1.1，其余指纹保持不变。
		if err := conn.BuildHandshakeState(); err != nil {
			raw.Close()
			return nil, err
		}
		for _, ext := range conn.Extensions {
			if alpn, ok := ext.(*utls.ALPNExtension); ok {
				alpn.AlpnProtocols = []string{"http/1.1"}
			}
		}
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		}
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	}
}
