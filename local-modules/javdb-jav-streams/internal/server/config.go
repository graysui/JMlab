package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// maxConfigHeader 与宿主一致：配置 JSON 上限 24 KiB，Base64 后更长，这里留出余量。
const maxConfigHeader = 40 << 10

// Config 是单次请求的不可变配置，由 X-JMlab-Module-Config 解码得到。
// 每个请求各自解码，不写入全局变量，避免一个宿主或旧请求的配置污染另一个。
type Config struct {
	JavdbHost       string
	Username        string
	Password        string
	SessionToken    string
	StreamTTL       time.Duration
	JableMirror     string
	MissAVMirror    string
	UpstreamProxy   string
	SignClientID    string
	SignSalt        string
	UserAgent       string
	AppVersion      string
	AppVersionLabel string
}

// ParseConfig 解码配置头。空值或 null 视为无配置。
func ParseConfig(header string) (Config, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return Config{}, nil
	}
	if len(header) > maxConfigHeader {
		return Config{}, errors.New("模块配置过大")
	}
	raw, err := base64.StdEncoding.DecodeString(header)
	if err != nil {
		return Config{}, errors.New("模块配置不是有效的 Base64")
	}
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return Config{}, errors.New("模块配置不是有效的 JSON")
	}
	cfg := Config{
		JavdbHost:     str(values, "javdbHost"),
		Username:      str(values, "javdbUsername"),
		Password:      str(values, "javdbPassword"),
		SessionToken:  str(values, "sessionToken"),
		JableMirror:   str(values, "jableMirror"),
		MissAVMirror:  str(values, "missavMirror"),
		UpstreamProxy: str(values, "upstreamProxy"),
		SignClientID:  str(values, "signClientId"),
		SignSalt:      str(values, "signSalt"),
		UserAgent:     str(values, "userAgent"),
		AppVersion:    str(values, "appVersion"),
	}
	if minutes, ok := num(values, "streamTtlMinutes"); ok && minutes > 0 {
		if minutes > 24*60 {
			minutes = 24 * 60
		}
		cfg.StreamTTL = time.Duration(minutes * float64(time.Minute))
	}
	return cfg, nil
}

// Fingerprint 返回配置中影响上游行为的部分的摘要，用于判断是否需要重建客户端。
// 不包含任何可还原的凭据：只在进程内比较，不输出、不记录。
func (c Config) Fingerprint() string {
	parts := []string{
		c.JavdbHost, c.SessionToken, c.JableMirror, c.MissAVMirror, c.UpstreamProxy,
		c.SignClientID, c.SignSalt, c.UserAgent, c.AppVersion, strconv.FormatInt(int64(c.StreamTTL), 10),
	}
	return strings.Join(parts, "\x00")
}

func str(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func num(m map[string]any, key string) (float64, bool) {
	switch v := m[key].(type) {
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

// splitMirrors 把用户填写的镜像拆成列表，支持逗号、空格、换行分隔。
func splitMirrors(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == ';' })
}
