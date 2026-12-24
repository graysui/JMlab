// Package code 负责番号提取、规范化及版本/字幕标签识别。
package code

import (
	"net/url"
	"regexp"
	"strings"
)

var versionSuffixes = []string{
	"-uncensored-leak",
	"-uncensored-leaked",
	"-uncensored",
	"-chinese-subtitle",
	"-chinese-subtitles",
	"-english-subtitle",
	"-english-subtitles",
	"-reducing-mosaic",
	"-reduced-mosaic",
}

var (
	shortSuffixRe = regexp.MustCompile(`-(?:uc|c|u)$`)
	fc2PPVRe      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])fc2\s*[-_ ]?\s*ppv\s*[-_ ]*(\d{4,12})(?:\D|$)`)
	fc2Re         = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])fc2\s*[-_ ]+(\d{4,12})(?:\D|$)`)
	dateCodeRe    = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([a-z0-9]{1,15})[-_ ]+(\d{6})[-_](\d{3,4})(?:\D|$)`)
	dateOnlyRe    = regexp.MustCompile(`(?:^|\D)(\d{6})[-_](\d{3,4})(?:\D|$)`)
	stdCodeRe     = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([a-z0-9]{1,10}(?:-[a-z0-9]{1,10}){0,2})[-_]+(\d{2,9}[a-z]?)(?:\D|$)`)
	compactRe     = regexp.MustCompile(`(?i)^([a-z]{2,10})(\d{2,6})$`)
	hasLetter     = regexp.MustCompile(`(?i)[a-z]`)

	chineseSubRe     = regexp.MustCompile(`(?i)chinese-subtitle|中文字幕|中文\s*字幕`)
	uncensoredLeakRe = regexp.MustCompile(`(?i)uncensored-leak|无码流出|無碼流出`)
	uncensoredRe     = regexp.MustCompile(`(?i)uncensored|无码|無碼|無修正`)
	englishSubRe     = regexp.MustCompile(`(?i)english-subtitle|英文字幕`)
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

// Extract 从 slug 或标题中提取小写连字符番号；找不到返回空串。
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
	if m := compactRe.FindStringSubmatch(value); m != nil {
		return m[1] + "-" + m[2]
	}
	return ""
}

// Normalize 归一番号，去掉版本短后缀。
func Normalize(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}
	value = StripVersionSuffixes(value)
	value = shortSuffixRe.ReplaceAllString(value, "")
	return Extract(value)
}

// Display 返回大写连字符形式，例如 abc-123 -> ABC-123。
func Display(normalized string) string { return strings.ToUpper(normalized) }

// Editions 识别文本或 slug 中的字幕/无码版本特征。
type Editions struct {
	ChineseSub     bool
	EnglishSub     bool
	UncensoredLeak bool
	Uncensored     bool
}

// DetectEditions 从 slug 与附加标签文本识别版本。
func DetectEditions(slug, labels string) Editions {
	combined := slug + " " + labels
	ed := Editions{
		ChineseSub: chineseSubRe.MatchString(combined),
		EnglishSub: englishSubRe.MatchString(combined),
	}
	if uncensoredLeakRe.MatchString(combined) {
		ed.UncensoredLeak = true
	} else if uncensoredRe.MatchString(combined) {
		ed.Uncensored = true
	}
	return ed
}
