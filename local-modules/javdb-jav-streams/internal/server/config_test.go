package server

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func encode(json string) string { return base64.StdEncoding.EncodeToString([]byte(json)) }

func TestParseConfigEmptyAndNull(t *testing.T) {
	for _, h := range []string{"", "   ", encode("null"), encode("{}")} {
		cfg, err := ParseConfig(h)
		if err != nil {
			t.Errorf("%q: %v", h, err)
		}
		if cfg.JavdbHost != "" || cfg.StreamTTL != 0 {
			t.Errorf("%q: %+v", h, cfg)
		}
	}
}

func TestParseConfigFields(t *testing.T) {
	cfg, err := ParseConfig(encode(`{"javdbHost":" https://h.example ","javdbUsername":"u","javdbPassword":"p","sessionToken":"tok","streamTtlMinutes":45,"jableMirror":"a.example,b.example","upstreamProxy":"socks5://127.0.0.1:1080"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.JavdbHost != "https://h.example" || cfg.Username != "u" || cfg.Password != "p" || cfg.SessionToken != "tok" {
		t.Errorf("%+v", cfg)
	}
	if cfg.StreamTTL != 45*time.Minute {
		t.Errorf("StreamTTL = %v", cfg.StreamTTL)
	}
	if got := splitMirrors(cfg.JableMirror); len(got) != 2 || got[1] != "b.example" {
		t.Errorf("mirrors = %v", got)
	}
}

func TestParseConfigStreamTTLAcceptsStringAndClamps(t *testing.T) {
	cfg, _ := ParseConfig(encode(`{"streamTtlMinutes":"30"}`))
	if cfg.StreamTTL != 30*time.Minute {
		t.Errorf("字符串形式的数字应被接受: %v", cfg.StreamTTL)
	}
	cfg, _ = ParseConfig(encode(`{"streamTtlMinutes":99999}`))
	if cfg.StreamTTL != 24*time.Hour {
		t.Errorf("应限制在 24 小时: %v", cfg.StreamTTL)
	}
	cfg, _ = ParseConfig(encode(`{"streamTtlMinutes":-5}`))
	if cfg.StreamTTL != 0 {
		t.Errorf("非正数应忽略: %v", cfg.StreamTTL)
	}
}

func TestParseConfigRejectsBadInput(t *testing.T) {
	if _, err := ParseConfig("!!!not-base64!!!"); err == nil {
		t.Error("非 Base64 应失败")
	}
	if _, err := ParseConfig(encode(`[1,2,3]`)); err == nil {
		t.Error("非对象 JSON 应失败")
	}
	if _, err := ParseConfig(strings.Repeat("A", maxConfigHeader+1)); err == nil {
		t.Error("过大的配置应失败")
	}
}

func TestParseConfigIgnoresWrongTypes(t *testing.T) {
	cfg, err := ParseConfig(encode(`{"javdbHost":123,"javdbPassword":["x"],"sessionToken":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.JavdbHost != "" || cfg.Password != "" || cfg.SessionToken != "" {
		t.Errorf("类型错误的字段应被忽略: %+v", cfg)
	}
}

func TestParseConfigDoesNotShareState(t *testing.T) {
	a, _ := ParseConfig(encode(`{"javdbHost":"https://a.example"}`))
	b, _ := ParseConfig(encode(`{"javdbHost":"https://b.example"}`))
	if a.JavdbHost != "https://a.example" || b.JavdbHost != "https://b.example" {
		t.Fatalf("a=%+v b=%+v", a, b)
	}
}

func TestFingerprintChangesWithRelevantFields(t *testing.T) {
	base := Config{JavdbHost: "https://h", SessionToken: "t"}
	if base.Fingerprint() != base.Fingerprint() {
		t.Fatal("同一配置的指纹应稳定")
	}
	for name, changed := range map[string]Config{
		"host":  {JavdbHost: "https://other", SessionToken: "t"},
		"token": {JavdbHost: "https://h", SessionToken: "t2"},
		"proxy": {JavdbHost: "https://h", SessionToken: "t", UpstreamProxy: "socks5://x:1"},
		"ttl":   {JavdbHost: "https://h", SessionToken: "t", StreamTTL: time.Minute},
	} {
		if changed.Fingerprint() == base.Fingerprint() {
			t.Errorf("%s 变化应改变指纹", name)
		}
	}
	// 用户名密码只用于登录动作，不影响上游客户端，不应改变指纹。
	if (Config{JavdbHost: "https://h", SessionToken: "t", Username: "u", Password: "p"}).Fingerprint() != base.Fingerprint() {
		t.Error("用户名密码不应进入指纹")
	}
}
