package javdb

import (
	"net/url"
	"regexp"
	"strings"
)

// 封面源。App 返回的图片地址是加密的，直接下载是乱码；把路径改写到未加密的
// 静态站即可。宿主图片服务对 jdbstatic.com 还会经 wsrv.nl 重试，所以首选它。
const staticCoverHost = "https://c0.jdbstatic.com"

// 加密图片地址里的 token 段，例如 /rhe951l4q/covers/zb/ZbX7.jpg。
var coverPathRe = regexp.MustCompile(`(/(?:covers|small_covers|thumbs|samples)/[A-Za-z0-9]{2}/[A-Za-z0-9_-]+\.(?:jpg|jpeg|png|webp))`)

// StaticCoverURL 把 App 返回的图片地址改写为未加密静态站地址。
// 无法识别路径时返回空串，调用方不得退回加密地址。
func StaticCoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	match := staticPath(parsed.Path)
	if match == "" {
		return ""
	}
	return staticCoverHost + match
}

// staticPath 从 App 返回的图片路径里取出静态站路径。
// App 的小封面目录 small_covers 在静态站上对应 thumbs，直接用 small_covers 会 404
// （实测经 wsrv.nl 取 small_covers 为 404，thumbs 为 200），所以所有路径都要走这里。
func staticPath(path string) string {
	match := coverPathRe.FindString(path)
	if match == "" {
		return ""
	}
	return strings.Replace(match, "/small_covers/", "/thumbs/", 1)
}

// CoverFromID 用 JavDB 内部 ID 拼静态站封面地址：/covers/<ID前两位小写>/<ID>.jpg。
func CoverFromID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) < 2 || !regexp.MustCompile(`^[A-Za-z0-9]+$`).MatchString(id) {
		return ""
	}
	return staticCoverHost + "/covers/" + strings.ToLower(id[:2]) + "/" + id + ".jpg"
}

// PrefixCoverURL 用 /startup 返回的 web_image_prefix 拼同一张图。
// 前缀必须是 https，且不能带账号、查询或片段。
func PrefixCoverURL(prefix, raw string) string {
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	parsed, err := url.Parse(prefix)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	target, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	match := staticPath(target.Path)
	if match == "" {
		return ""
	}
	return prefix + match
}

// MissAVCoverURL 拼 MissAV 的封面地址。该源需要 Referer，宿主拉图不带 Referer，仅作最后兜底。
func MissAVCoverURL(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" || strings.ContainsAny(code, "/?#\\ ") {
		return ""
	}
	return "https://fourhoi.com/" + code + "/cover-n.jpg"
}
