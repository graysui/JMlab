// Command smoke-missav 执行阶段 0 的 MissAV 单样本只读探测。
// 仅用于验证当前网络下的镜像可达性、分类路径、详情页结构、最高清晰度 HLS 及宿主无 Referer 封面/中继拉流。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"javsites/pkg/httpx"
	"javsites/pkg/unpack"
)

var (
	defaultMirrors = []string{"missav.ai", "missav.ws", "missav123.com", "missav.live"}
	categoryPaths  = []struct {
		id   string
		path string
	}{
		{"today-hot", "/cn/today-hot"},
		{"weekly-hot", "/cn/weekly-hot"},
		{"new", "/cn/new"},
		{"release", "/cn/release"},
		{"chinese-subtitle", "/cn/chinese-subtitle"},
		{"uncensored-leak", "/cn/uncensored-leak"},
		{"uncensored", "/cn/uncensored"},
		{"fc2-check", "/cn/fc2"},
		{"uncensored-alt", "/cn/genres/%E6%97%A0%E7%A0%81"},
	}
	slugHrefRe = regexp.MustCompile(`href="https?://[^"/]+/(?:dm\d*/)?(?:cn/)?([a-z0-9][a-z0-9-]{2,120})(?:[?#"]|$)`)
	ogTitleRe  = regexp.MustCompile(`(?i)<meta\s+property="og:title"\s+content="([^"]*)"`)
	ogImageRe  = regexp.MustCompile(`(?i)<meta\s+property="og:image"\s+content="([^"]*)"`)
	ogDurRe    = regexp.MustCompile(`(?i)<meta\s+property="og:video:duration"\s+content="([^"]*)"`)
	m3u8URLRe  = regexp.MustCompile(`https://[^'"\s;\\]+\.m3u8(?:\?[^'"\s;\\]*)?`)
	resInfRe   = regexp.MustCompile(`RESOLUTION=(\d+)x(\d+)`)
	bwInfRe    = regexp.MustCompile(`BANDWIDTH=(\d+)`)
)

func main() {
	proxyURL := flag.String("proxy", "", "可选代理地址 (http/https/socks5)")
	mirrorsRaw := flag.String("mirrors", strings.Join(defaultMirrors, ","), "逗号分隔镜像列表")
	flag.Parse()

	client, err := httpx.New(httpx.Options{Proxy: *proxyURL, Timeout: 12 * time.Second, Browser: true})
	if err != nil {
		fmt.Fprintf(os.Stderr, "创建客户端失败: %v\n", err)
		os.Exit(1)
	}

	mirrors := []string{}
	for _, m := range strings.Split(*mirrorsRaw, ",") {
		if m = strings.TrimSpace(m); m != "" {
			mirrors = append(mirrors, m)
		}
	}

	headersFor := func(host string) map[string]string {
		return map[string]string{
			"User-Agent":      httpx.ChromeUA,
			"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			"Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
			"Referer":         "https://" + host + "/",
			"Origin":          "https://" + host,
		}
	}

	ctx := context.Background()
	workingHost := ""
	var sampleSlug string

	fmt.Println("=== 1. 探测可用镜像 (/cn/today-hot) ===")
	for _, host := range mirrors {
		resp, err := client.Do(ctx, "GET", "https://"+host+"/cn/today-hot", headersFor(host), nil)
		if err != nil {
			fmt.Printf("  [%s] 错误: %v\n", host, err)
			continue
		}
		blocked := httpx.Blocked(resp)
		slugs := extractSlugs(string(resp.Body))
		fmt.Printf("  [%s] HTTP=%d bytes=%d blocked=%v slugs=%d\n", host, resp.Status, len(resp.Body), blocked, len(slugs))
		if resp.Status == 200 && !blocked && len(slugs) > 0 {
			workingHost = host
			sampleSlug = slugs[0]
			break
		}
		time.Sleep(1500 * time.Millisecond)
	}
	if workingHost == "" {
		fmt.Println("未找到当前网络可直接访问的 MissAV 镜像。")
		os.Exit(2)
	}
	fmt.Printf("选用镜像: %s, 样本 slug: %s\n", workingHost, sampleSlug)

	fmt.Println("\n=== 2. 探测各分类路径 ===")
	for _, cat := range categoryPaths {
		time.Sleep(1500 * time.Millisecond)
		resp, err := client.Do(ctx, "GET", "https://"+workingHost+cat.path, headersFor(workingHost), nil)
		if err != nil {
			fmt.Printf("  [%s] %s -> 错误: %v\n", cat.id, cat.path, err)
			continue
		}
		slugs := extractSlugs(string(resp.Body))
		hasPage2 := strings.Contains(string(resp.Body), "page=2")
		fmt.Printf("  [%s] %s -> HTTP=%d blocked=%v slugs=%d hasPage2=%v finalURL=%s\n",
			cat.id, cat.path, resp.Status, httpx.Blocked(resp), len(slugs), hasPage2, resp.URL)
	}

	fmt.Printf("\n=== 3. 单样本详情与流提取 (/cn/%s) ===\n", sampleSlug)
	time.Sleep(1500 * time.Millisecond)
	detailResp, err := client.Do(ctx, "GET", "https://"+workingHost+"/cn/"+sampleSlug, headersFor(workingHost), nil)
	if err != nil {
		fmt.Printf("详情请求错误: %v\n", err)
		os.Exit(3)
	}
	body := string(detailResp.Body)
	fmt.Printf("详情 HTTP=%d bytes=%d blocked=%v\n", detailResp.Status, len(body), httpx.Blocked(detailResp))
	if m := ogTitleRe.FindStringSubmatch(body); m != nil {
		fmt.Printf("  og:title = %s\n", truncate(m[1], 100))
	}
	coverURL := ""
	if m := ogImageRe.FindStringSubmatch(body); m != nil {
		coverURL = m[1]
		fmt.Printf("  og:image = %s\n", coverURL)
	}
	if m := ogDurRe.FindStringSubmatch(body); m != nil {
		fmt.Printf("  og:video:duration = %s\n", m[1])
	}
	fmt.Printf("  has thumbnail/genres/actresses: genres=%v actresses=%v makers=%v series=%v\n",
		strings.Contains(body, "/cn/genres/"),
		strings.Contains(body, "/cn/actresses/"),
		strings.Contains(body, "/cn/makers/"),
		strings.Contains(body, "/cn/series/"),
	)

	unpacked := unpack.All(body)
	fmt.Printf("  packed blocks decoded: %d\n", len(unpacked))
	var m3u8s []string
	seen := map[string]bool{}
	for _, block := range unpacked {
		for _, u := range m3u8URLRe.FindAllString(block, -1) {
			if !seen[u] {
				seen[u] = true
				m3u8s = append(m3u8s, u)
			}
		}
	}
	fmt.Printf("  解包得到 m3u8 (%d 条):\n", len(m3u8s))
	for _, u := range m3u8s {
		fmt.Printf("    - %s\n", u)
	}

	if len(m3u8s) > 0 {
		fmt.Println("\n=== 4. 模拟宿主中继 (标准 net/http 无 utls) 校验 m3u8 与最高清晰度 ===")
		master := m3u8s[0]
		for _, u := range m3u8s {
			if strings.Contains(u, "playlist.m3u8") {
				master = u
				break
			}
		}
		relayClient := &http.Client{Timeout: 12 * time.Second}
		relayHeaders := map[string]string{
			"User-Agent": httpx.ChromeUA,
			"Referer":    "https://" + workingHost + "/",
			"Origin":     "https://" + workingHost,
		}
		st, text, err := plainGet(relayClient, master, relayHeaders)
		fmt.Printf("  主清单 %s -> HTTP=%d err=%v bytes=%d\n", master, st, err, len(text))
		if err == nil && st == 200 && strings.Contains(text, "#EXT-X-STREAM-INF") {
			bestURL, bestRes, bestBW := pickBestVariant(master, text)
			fmt.Printf("  主清单包含多清晰度，选中最高: %s (height=%d bw=%d)\n", bestURL, bestRes, bestBW)
			st2, text2, err2 := plainGet(relayClient, bestURL, relayHeaders)
			fmt.Printf("  子清单 -> HTTP=%d err=%v bytes=%d hasEXTINF=%v hasAES=%v\n",
				st2, err2, len(text2), strings.Contains(text2, "#EXTINF"), strings.Contains(text2, "EXT-X-KEY"))
			if seg := firstSegment(bestURL, text2); seg != "" {
				st3, b3, err3 := plainRangeGet(relayClient, seg, relayHeaders)
				fmt.Printf("  首分片 %s -> HTTP=%d err=%v bytes=%d firstByte=0x%02x\n", seg, st3, err3, len(b3), firstByte(b3))
			}
		} else if err == nil && st == 200 && strings.Contains(text, "#EXTINF") {
			if seg := firstSegment(master, text); seg != "" {
				st3, b3, err3 := plainRangeGet(relayClient, seg, relayHeaders)
				fmt.Printf("  首分片 %s -> HTTP=%d err=%v bytes=%d firstByte=0x%02x\n", seg, st3, err3, len(b3), firstByte(b3))
			}
		}
	}

	if coverURL != "" {
		fmt.Println("\n=== 5. 模拟宿主封面下载 (标准 net/http 无 Referer 无 utls) ===")
		imgClient := &http.Client{Timeout: 12 * time.Second}
		req, _ := http.NewRequest("GET", coverURL, nil)
		req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36")
		resp, err := imgClient.Do(req)
		if err != nil {
			fmt.Printf("  封面下载错误: %v\n", err)
		} else {
			defer resp.Body.Close()
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			fmt.Printf("  封面 HTTP=%d Content-Type=%s sampleBytes=%d\n", resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
		}
	}
}

func extractSlugs(body string) []string {
	skip := map[string]bool{
		"today-hot": true, "weekly-hot": true, "monthly-hot": true, "new": true,
		"release": true, "chinese-subtitle": true, "english-subtitle": true,
		"uncensored-leak": true, "uncensored": true, "genres": true, "actresses": true,
		"makers": true, "series": true, "directors": true, "labels": true, "search": true,
		"login": true, "register": true, "dm18": true, "dm29": true, "dm515": true,
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range slugHrefRe.FindAllStringSubmatch(body, -1) {
		slug := strings.ToLower(m[1])
		if skip[slug] || !strings.ContainsAny(slug, "0123456789") || strings.HasPrefix(slug, "dm") && !strings.Contains(slug, "-") {
			continue
		}
		if !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	return out
}

func plainGet(c *http.Client, target string, hdr map[string]string) (int, string, error) {
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		return 0, "", err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	return resp.StatusCode, string(b), err
}

func plainRangeGet(c *http.Client, target string, hdr map[string]string) (int, []byte, error) {
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-187")
	resp, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 188))
	return resp.StatusCode, b, err
}

func pickBestVariant(baseURL, m3u8 string) (string, int, int) {
	base, _ := url.Parse(baseURL)
	lines := strings.Split(m3u8, "\n")
	bestURL, bestH, bestBW := "", -1, -1
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			continue
		}
		h, bw := 0, 0
		if m := resInfRe.FindStringSubmatch(line); m != nil {
			h, _ = strconv.Atoi(m[2])
		}
		if m := bwInfRe.FindStringSubmatch(line); m != nil {
			bw, _ = strconv.Atoi(m[1])
		}
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimSpace(lines[j])
			if next == "" || strings.HasPrefix(next, "#") {
				continue
			}
			u, err := url.Parse(next)
			if err == nil && base != nil {
				resolved := base.ResolveReference(u).String()
				if h > bestH || (h == bestH && bw > bestBW) {
					bestURL, bestH, bestBW = resolved, h, bw
				}
			}
			break
		}
	}
	return bestURL, bestH, bestBW
}

func firstSegment(baseURL, m3u8 string) string {
	base, _ := url.Parse(baseURL)
	for _, raw := range strings.Split(m3u8, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err == nil && base != nil {
			return base.ResolveReference(u).String()
		}
	}
	return ""
}

func firstByte(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

func truncate(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "..."
}
