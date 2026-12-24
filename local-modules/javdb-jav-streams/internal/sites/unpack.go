package sites

import (
	"regexp"
	"strconv"
	"strings"
)

// Dean Edwards 的 p,a,c,k,e,d 打包器。只做字符串还原，不执行任何 JS。
var packerRe = regexp.MustCompile(`(?s)eval\(function\(p,a,c,k,e,d\)\{.*?\}\('(.*?)',\s*(\d+),\s*(\d+),\s*'([^']*)'\s*\.split\('\|'\)`)

const (
	maxPackerBase  = 62
	maxPackerCount = 200000
)

// toBase 把 n 转成 base 进制的字符串，与打包器的编码一致（0-9a-z，超过 36 用大写）。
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

var wordRe = regexp.MustCompile(`\b\w+\b`)

// Unpack 还原打包脚本，失败（格式不符或参数异常）返回空串和 false。
// 参数异常（进制 ≤1、数量过大）直接拒绝，避免死循环和无界内存分配。
func Unpack(script string) (string, bool) {
	m := packerRe.FindStringSubmatch(script)
	if m == nil {
		return "", false
	}
	packed := m[1]
	base, err1 := strconv.Atoi(m[2])
	count, err2 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || base <= 1 || base > maxPackerBase || count < 0 || count > maxPackerCount {
		return "", false
	}
	keys := strings.Split(m[4], "|")
	lookup := make(map[string]string, count)
	for i := 0; i < count; i++ {
		key := toBase(i, base)
		if i < len(keys) && keys[i] != "" {
			lookup[key] = keys[i]
		} else {
			lookup[key] = key
		}
	}
	out := wordRe.ReplaceAllStringFunc(packed, func(word string) string {
		if v, ok := lookup[word]; ok {
			return v
		}
		return word
	})
	return out, true
}
