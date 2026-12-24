package jmlab

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

const maxConfigHeaderBytes = 40 << 10

// DecodeConfigHeader 解码宿主随每个请求传入的 X-JMlab-Module-Config。
// 空值或 JSON null 均按空配置处理。
func DecodeConfigHeader(header string) (map[string]any, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return map[string]any{}, nil
	}
	if len(header) > maxConfigHeaderBytes {
		return nil, errors.New("模块配置过大")
	}
	raw, err := base64.StdEncoding.DecodeString(header)
	if err != nil {
		return nil, errors.New("模块配置不是有效的 Base64")
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return map[string]any{}, nil
	}
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, errors.New("模块配置不是有效的 JSON")
	}
	if values == nil {
		values = map[string]any{}
	}
	return values, nil
}

// ConfigStr 读取去首尾空白的字符串配置值。
func ConfigStr(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// ConfigNum 读取数字配置值（兼容字符串数字）。
func ConfigNum(m map[string]any, key string) (float64, bool) {
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	default:
		return 0, false
	}
}
