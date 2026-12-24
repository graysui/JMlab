// Package code 负责番号的归一、提取和版本后缀识别。
//
// 规则参考 UAV-Downloader 的 video_identity.canonical_code：番号来自 URL slug
// 或标题，比较前统一成小写连字符形式，并去掉版本后缀。
package code

import (
	"net/url"
	"regexp"
	"strings"
)

// 版本后缀，顺序与 UAV-Downloader 一致，可连续出现。
var versionSuffixes = []string{
	"-uncensored-leak",
	"-chinese-subtitle",
	"-chinese-subtitles",
	"-english-subtitle",
	"-english-subtitles",
	"-reducing-mosaic",
	"-reduced-mosaic",
}

// 榜单与站点中常见的短后缀写法：-c、-uc、-u。
// 只在 Normalize 的最后一步按“末尾独立段”剥离，避免误伤番号本体。
var shortSuffixRe = regexp.MustCompile(`-(?:uc|c|u)$`)

var (
	fc2PPVRe   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])fc2\s*[-_ ]?\s*ppv\s*[-_ ]*(\d{4,9})(?:\D|$)`)
	fc2Re      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])fc2\s*[-_ ]+(\d{4,9})(?:\D|$)`)
	dateCodeRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([a-z0-9]{1,15})[-_ ]+(\d{6})[-_](\d{3,4})(?:\D|$)`)
	dateOnlyRe = regexp.MustCompile(`(?:^|\D)(\d{6})[-_](\d{3,4})(?:\D|$)`)
	stdCodeRe  = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([a-z0-9]{1,10}(?:-[a-z0-9]{1,10}){0,2})[-_]+(\d{2,9})(?:\D|$)`)
	// 无连字符的紧凑番号，例如 mdhg0020、mcy0244、abc123。
	compactRe = regexp.MustCompile(`(?i)^([a-z]{2,10})(\d{2,6})$`)
	hasLetter = regexp.MustCompile(`(?i)[a-z]`)
)

// StripVersionSuffixes 去掉 slug 末尾的版本后缀（可连续多个）。
func StripVersionSuffixes(text string) string {
	for changed := true; changed; {
		changed = false
		for _, suffix := range versionSuffixes {
			if strings.HasSuffix(text, suffix) {
				text = strings.TrimSuffix(text, suffix)
				changed = true
				break
			}
		}
	}
	return text
}

// Extract 从 URL slug 或标题中提取番号，返回小写连字符形式；找不到返回空串。
func Extract(text string) string {
	value := text
	if decoded, err := url.PathUnescape(text); err == nil {
		value = decoded
	}
	value = strings.ToLower(strings.TrimSpace(value))
	value = StripVersionSuffixes(strings.TrimRight(value, "/"))

	if m := fc2PPVRe.FindStringSubmatch(value); m != nil {
		return "fc2-ppv-" + m[1]
	}
	if m := fc2Re.FindStringSubmatch(value); m != nil {
		return "fc2-" + m[1]
	}
	if m := dateCodeRe.FindStringSubmatch(value); m != nil && hasLetter.MatchString(m[1]) {
		return m[1] + "-" + m[2] + "-" + m[3]
	}
	if m := dateOnlyRe.FindStringSubmatch(value); m != nil {
		return m[1] + "-" + m[2]
	}
	if m := stdCodeRe.FindStringSubmatch(value); m != nil && hasLetter.MatchString(m[1]) {
		return strings.ReplaceAll(m[1], "_", "-") + "-" + m[2]
	}
	// slug 是单段紧凑番号时（mdhg0020），拆成 前缀-数字。
	if m := compactRe.FindStringSubmatch(value); m != nil {
		return m[1] + "-" + m[2]
	}
	return ""
}

// Normalize 把用户或榜单给出的番号归一成小写连字符形式，并去掉 -c/-uc/-u 等后缀。
// 无法识别时返回空串。
func Normalize(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}
	value = StripVersionSuffixes(value)
	value = shortSuffixRe.ReplaceAllString(value, "")
	return Extract(value)
}

// Same 判断两个文本是否指向同一个番号。任一方无法识别时返回 false。
func Same(a, b string) bool {
	left, right := Normalize(a), Normalize(b)
	return left != "" && left == right
}

// Display 返回用于展示的大写连字符形式，例如 abc-123 → ABC-123。
func Display(normalized string) string { return strings.ToUpper(normalized) }

// SlugOf 取 URL 路径最后一段并转小写，用于从站点页面地址提取 slug。
func SlugOf(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	path := strings.TrimRight(parsed.Path, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		path = path[i+1:]
	}
	if decoded, err := url.PathUnescape(path); err == nil {
		path = decoded
	}
	return strings.ToLower(path)
}
