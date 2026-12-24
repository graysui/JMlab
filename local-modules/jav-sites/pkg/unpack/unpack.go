// Package unpack 静态还原 Dean Edwards 的 p,a,c,k,e,d 打包脚本，不执行任何 JS。
package unpack

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	maxPackerBase  = 62
	maxPackerCount = 200000
)

var (
	// 兼容 eval(function(p,a,c,k,e,d){...}('...',base,count,'...'.split('|')))，支持字面量内的反斜杠转义。
	packerTupleRe = regexp.MustCompile(`(?s)\}\s*\(\s*'((?:\\.|[^'\\])*)'\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*'((?:\\.|[^'\\])*)'\s*\.split\('\|'\)`)
	wordRe        = regexp.MustCompile(`\b[0-9a-zA-Z]+\b`)
	escapeRe      = regexp.MustCompile(`(?i)\\(u[0-9a-f]{4}|x[0-9a-f]{2}|[\\'"nrt/])`)
)

func unescapeLiteral(value string) string {
	return escapeRe.ReplaceAllStringFunc(value, func(seq string) string {
		esc := seq[1:]
		switch {
		case len(esc) == 5 && (esc[0] == 'u' || esc[0] == 'U'):
			if n, err := strconv.ParseInt(esc[1:], 16, 32); err == nil {
				return string(rune(n))
			}
		case len(esc) == 3 && (esc[0] == 'x' || esc[0] == 'X'):
			if n, err := strconv.ParseInt(esc[1:], 16, 32); err == nil {
				return string(rune(n))
			}
		case esc == "n":
			return "\n"
		case esc == "r":
			return "\r"
		case esc == "t":
			return "\t"
		default:
			return esc
		}
		return seq
	})
}

func toBase(n, base int) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if n == 0 {
		return "0"
	}
	var out []byte
	for n > 0 {
		out = append([]byte{digits[n%base]}, out...)
		n /= base
	}
	return string(out)
}

// All 从文本或 HTML 中提取并静态还原所有 p,a,c,k,e,d 载荷。
func All(text string) []string {
	matches := packerTupleRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		base, err1 := strconv.Atoi(m[2])
		count, err2 := strconv.Atoi(m[3])
		if err1 != nil || err2 != nil || base < 2 || base > maxPackerBase || count < 0 || count > maxPackerCount {
			continue
		}
		payload := unescapeLiteral(m[1])
		words := strings.Split(unescapeLiteral(m[4]), "|")
		dict := make(map[string]string, count)
		for i := 0; i < count && i < len(words); i++ {
			if words[i] != "" {
				dict[toBase(i, base)] = words[i]
			}
		}
		decoded := wordRe.ReplaceAllStringFunc(payload, func(w string) string {
			if v, ok := dict[w]; ok {
				return v
			}
			return w
		})
		out = append(out, decoded)
	}
	return out
}

// First 返回首个成功还原的载荷。
func First(text string) (string, bool) {
	all := All(text)
	if len(all) == 0 {
		return "", false
	}
	return all[0], true
}
