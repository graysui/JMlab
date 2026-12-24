// Command smoke 是联网冒烟测试，由用户在自己的网络里运行，用来确认真实上游是否可用。
//
// 它只读：不写文件、不保存凭据、不打印 token 或密码。
//
// 环境变量（都可选）：
//
//	JAVDB_HOST       JavDB 接口主机，默认 https://apidd.czssdgz.com
//	JAVDB_USERNAME   登录用户名（与 JAVDB_PASSWORD 同时提供才会测试登录和 Top250）
//	JAVDB_PASSWORD   登录密码
//	JAVDB_TOKEN      已有的登录凭据（提供后跳过登录，直接测 Top250）
//	UPSTREAM_PROXY   http/https/socks5 代理，只用于页面请求
//	SMOKE_CODE       用于测试 Jable/MissAV 的番号，默认取日榜第一条
//
// 注意：账号同一时间只允许一个会话，登录会让手机 App 被挤下线。
package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"javdbjav/internal/code"
	"javdbjav/internal/httpx"
	"javdbjav/internal/javdb"
	"javdbjav/internal/sites"
)

type row struct{ item, status, detail string }

var rows []row

func report(item, status, detail string) {
	rows = append(rows, row{item, status, detail})
	fmt.Printf("%-34s %-8s %s\n", item, status, detail)
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	host := env("JAVDB_HOST", javdb.DefaultHost)
	proxy := os.Getenv("UPSTREAM_PROXY")
	fmt.Printf("JavDB 主机：%s\n代理：%s\n\n", host, ifEmpty(proxy, "无"))

	apiHTTP, err := httpx.New(httpx.Options{Proxy: proxy, Timeout: 15 * time.Second})
	fatalIf(err)
	browser, err := httpx.New(httpx.Options{Proxy: proxy, Timeout: 15 * time.Second, Browser: true})
	fatalIf(err)

	token := os.Getenv("JAVDB_TOKEN")
	newClient := func(tok string) *javdb.Client {
		c, err := javdb.New(javdb.Config{Host: host, Token: tok}, apiHTTP)
		fatalIf(err)
		return c
	}
	api := newClient(token)

	// ---- JavDB ----
	section("JavDB 接口")
	var prefix string
	if data, err := api.Startup(ctx); err != nil {
		report("/startup（主机与签名）", "失败", describe(err))
	} else {
		prefix = rawString(data["web_image_prefix"])
		report("/startup（主机与签名）", "通过", ifEmpty(prefix, "未返回 web_image_prefix"))
	}

	var firstCode, firstID string
	for _, period := range []string{"daily", "weekly", "monthly"} {
		movies, err := api.Rankings(ctx, period)
		name := "/api/v1/rankings " + period
		switch {
		case err != nil:
			report(name, "失败", describe(err))
		case len(movies) == 0:
			report(name, "无数据", "接口通过但返回 0 条，字段可能变了")
		default:
			report(name, "通过", fmt.Sprintf("%d 条", len(movies)))
			if firstCode == "" {
				if s, ok := javdb.SummaryOf(movies[0], 1, prefix); ok {
					firstCode, firstID = s.Code, s.SourceID
				}
			}
		}
	}

	if token == "" && os.Getenv("JAVDB_USERNAME") != "" && os.Getenv("JAVDB_PASSWORD") != "" {
		tok, err := newClient("").Login(ctx, os.Getenv("JAVDB_USERNAME"), os.Getenv("JAVDB_PASSWORD"))
		if err != nil {
			report("登录 /api/v1/sessions", "失败", describe(err))
		} else {
			token = tok
			report("登录 /api/v1/sessions", "通过", "已获得凭据（不显示）。注意：手机 App 可能被挤下线")
		}
	} else if token == "" {
		report("登录", "跳过", "未提供 JAVDB_USERNAME/JAVDB_PASSWORD/JAVDB_TOKEN")
	}
	if token != "" {
		movies, err := newClient(token).Top250(ctx, 1, 25)
		switch {
		case err != nil:
			report("/api/v1/movies/top 第 1 页", "失败", describe(err))
		case len(movies) == 0:
			report("/api/v1/movies/top 第 1 页", "无数据", "接口通过但返回 0 条")
		default:
			report("/api/v1/movies/top 第 1 页", "通过", fmt.Sprintf("%d 条", len(movies)))
		}
	}

	if firstID != "" {
		movie, err := api.Detail(ctx, firstID)
		if err != nil {
			report("/api/v4/movies/{id} 详情", "失败", describe(err))
		} else {
			d, _ := javdb.DetailOf(movie, nil, prefix, "")
			report("/api/v4/movies/{id} 详情", "通过", fmt.Sprintf("标题=%q 时长=%s 评分(原始 score)=%s 封面候选=%d", d.Title, ptrInt(d.RuntimeSeconds), movie.Str("score"), len(d.Covers)))
			checkCovers(ctx, browser, d.Covers)
		}
	}

	// ---- 站点 ----
	section("Jable / MissAV")
	target := ifEmpty(os.Getenv("SMOKE_CODE"), firstCode)
	norm := code.Normalize(target)
	if norm == "" {
		report("站点取流", "跳过", "没有可用的番号（榜单为空且未设置 SMOKE_CODE）")
	} else {
		fmt.Printf("测试番号：%s\n", strings.ToUpper(norm))
		list := []sites.Site{
			sites.NewJable(sites.Config{Client: browser}),
			sites.NewMissAV(sites.Config{Client: browser}),
		}
		for _, site := range list {
			res, err := site.Lookup(ctx, norm)
			label := site.Name()
			switch {
			case err == nil:
				report(label+" 搜索并取流", "通过", fmt.Sprintf("页面=%s 中字=%v", res.PageURL, res.ChineseSub))
				checkPlaylist(ctx, browser, label, res)
			case err == sites.ErrNotFound:
				report(label+" 搜索并取流", "未命中", "站点可达，但没有这个番号（换一个 SMOKE_CODE 再试）")
			case err == httpx.ErrBlocked:
				report(label+" 搜索并取流", "被拦截", "Cloudflare 拦截或限流；可尝试镜像域名、代理，或换网络")
			default:
				report(label+" 搜索并取流", "失败", describe(err))
			}
		}
	}

	section("汇总")
	bad := 0
	for _, r := range rows {
		if r.status == "失败" || r.status == "被拦截" {
			bad++
		}
	}
	fmt.Printf("共 %d 项，其中失败或被拦截 %d 项。\n", len(rows), bad)
	fmt.Println("提示：本脚本在你的机器上运行，而 JMlab 宿主拉流时不使用代理，也不带 Chrome 指纹；")
	fmt.Println("      “通过”不代表宿主中继一定能播，需要在真实 Jellyfin 客户端里试播确认。")
	if bad > 0 {
		os.Exit(1)
	}
}

// 宿主图片服务对 jdbstatic.com 的取图顺序（internal/image/service.go）：
// 先经公共图片代理 wsrv.nl、images.weserv.nl，最后才直连，且不带 Referer。
// 实测直连 c0.jdbstatic.com 常被 Cloudflare 403，所以“能出图”取决于代理，而不是直连。
var imageProxies = []string{"https://wsrv.nl/?url=", "https://images.weserv.nl/?url="}

// checkCovers 按宿主的真实顺序测封面：每个候选先试代理，再试直连，只要有一条出图就算该候选可用。
// 直连结果单独列出作为参考。
func checkCovers(ctx context.Context, c httpx.Client, covers []string) {
	if len(covers) == 0 {
		report("封面", "无候选", "详情里没有可用封面路径")
		return
	}
	anyOK := false
	for i, u := range covers {
		name := fmt.Sprintf("封面[%d] %s", i+1, host(u))
		viaProxy := ""
		for _, p := range imageProxies {
			resp, err := c.Do(ctx, "GET", p+url.QueryEscape(u), map[string]string{"User-Agent": httpx.ChromeUA, "Accept": "image/*"}, nil)
			if err == nil && resp.Status == 200 && isImage(resp.Body) {
				viaProxy = host(p) + fmt.Sprintf(" %d 字节", len(resp.Body))
				break
			}
		}
		direct := "直连失败"
		hdr := map[string]string{"User-Agent": httpx.ChromeUA, "Accept": "image/*"}
		if resp, err := c.Do(ctx, "GET", u, hdr, nil); err != nil {
			direct = "直连失败：" + describe(err)
		} else if resp.Status != 200 {
			direct = fmt.Sprintf("直连 HTTP %d", resp.Status)
		} else if !isImage(resp.Body) {
			direct = "直连 HTTP 200 但内容不是图片"
		} else {
			direct = fmt.Sprintf("直连可用 %d 字节", len(resp.Body))
		}
		switch {
		case viaProxy != "":
			anyOK = true
			report(name, "通过", "经 "+viaProxy+"；"+direct)
		case strings.HasPrefix(direct, "直连可用"):
			anyOK = true
			report(name, "通过", direct)
		default:
			report(name, "失败", "代理与直连都无法取图；"+direct)
		}
	}
	if !anyOK {
		report("封面（汇总）", "失败", "所有候选都无法取图，宿主将没有封面")
	}
}

// checkPlaylist 用站点要求的请求头取一次 m3u8，确认地址当前可访问。
func checkPlaylist(ctx context.Context, c httpx.Client, label string, res *sites.Result) {
	hdr := map[string]string{"User-Agent": httpx.ChromeUA}
	for k, v := range res.Headers {
		hdr[k] = v
	}
	resp, err := c.Do(ctx, "GET", res.StreamURL, hdr, nil)
	name := label + " m3u8 可访问"
	switch {
	case err != nil:
		report(name, "失败", host(res.StreamURL)+" "+describe(err))
	case resp.Status != 200:
		report(name, "失败", fmt.Sprintf("%s HTTP %d", host(res.StreamURL), resp.Status))
	case !bytes.HasPrefix(bytes.TrimSpace(resp.Body), []byte("#EXTM3U")):
		report(name, "失败", host(res.StreamURL)+" HTTP 200 但内容不是 HLS 播放列表")
	default:
		report(name, "通过", fmt.Sprintf("%s，需要的请求头：%s", host(res.StreamURL), headerNames(res.Headers)))
	}
}

func isImage(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	ct := http.DetectContentType(b)
	return strings.HasPrefix(ct, "image/") || bytes.HasPrefix(b, []byte("\xff\xd8\xff"))
}

func headerNames(h map[string]string) string {
	if len(h) == 0 {
		return "无"
	}
	var names []string
	for k := range h {
		names = append(names, k)
	}
	return strings.Join(names, ",")
}

func host(raw string) string {
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(raw, "/?"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

// describe 把错误转成不含查询串的可读文本，避免把令牌打印出来。
func describe(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "?"); i >= 0 {
		msg = msg[:i]
	}
	return msg
}

func rawString(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	return strings.Trim(s, `"`)
}

func ptrInt(p *int) string {
	if p == nil {
		return "未知"
	}
	return fmt.Sprintf("%d 秒", *p)
}

func section(title string) { fmt.Printf("\n== %s ==\n", title) }

func env(key, def string) string { return ifEmpty(os.Getenv(key), def) }

func ifEmpty(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func fatalIf(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "初始化失败：", err)
		os.Exit(2)
	}
}
