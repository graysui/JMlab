package jdsign

import "testing"

// 黄金向量取自 javdb-cli v0.8.3 的 sign_test.go（MIT）。
func TestSignGolden(t *testing.T) {
	const want = "1784134914.lpw6vgqzsp.85b53cc0034eff62f361723615a3b8e3"
	if got := New("", "").Sign(1784134914); got != want {
		t.Fatalf("Sign = %q, want %q", got, want)
	}
}

func TestOverrideChangesSignature(t *testing.T) {
	base := New("", "").Sign(1784134914)
	if New("", "other-salt").Sign(1784134914) == base {
		t.Fatal("自定义 salt 未改变签名")
	}
	if got := New("custom", "").Sign(1784134914); got[:len("1784134914.custom.")] != "1784134914.custom." {
		t.Fatalf("自定义 clientID 未生效: %q", got)
	}
}
