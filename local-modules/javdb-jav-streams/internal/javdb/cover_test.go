package javdb

import "testing"

func TestStaticCoverURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://tp-iu.cmastd.com/rhe951l4q/covers/zb/ZbX7.jpg", "https://c0.jdbstatic.com/covers/zb/ZbX7.jpg"},
		{"https://tp.spfcas.com/rhe951l4q/covers/ek/eKXXvM.jpg", "https://c0.jdbstatic.com/covers/ek/eKXXvM.jpg"},
		{"https://x.example/tok/small_covers/ab/AbCd.jpg", "https://c0.jdbstatic.com/thumbs/ab/AbCd.jpg"},
		{"https://c0.jdbstatic.com/covers/ek/eKXXvM.jpg", "https://c0.jdbstatic.com/covers/ek/eKXXvM.jpg"},
		// 识别不出路径时必须返回空，不能退回加密地址。
		{"https://x.example/other/path.jpg", ""},
		{"not a url", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := StaticCoverURL(c.in); got != c.want {
			t.Errorf("StaticCoverURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCoverFromID(t *testing.T) {
	if got := CoverFromID("NQ9Y6N"); got != "https://c0.jdbstatic.com/covers/nq/NQ9Y6N.jpg" {
		t.Errorf("CoverFromID = %q", got)
	}
	for _, bad := range []string{"", "a", "ab/cd", "ab cd", "ab?x"} {
		if got := CoverFromID(bad); got != "" {
			t.Errorf("CoverFromID(%q) = %q, want empty", bad, got)
		}
	}
}

func TestPrefixCoverURL(t *testing.T) {
	enc := "https://tp-iu.cmastd.com/rhe951l4q/covers/zb/ZbX7.jpg"
	if got := PrefixCoverURL("https://img.example.com/", enc); got != "https://img.example.com/covers/zb/ZbX7.jpg" {
		t.Errorf("PrefixCoverURL = %q", got)
	}
	// 真实测试：small_covers 在静态站上 404，必须和 StaticCoverURL 一样改写成 thumbs。
	small := "https://tp.spfcas.com/rhe951l4q/small_covers/82/82gYMO.jpg"
	if got := PrefixCoverURL("https://c0.jdbstatic.com/", small); got != "https://c0.jdbstatic.com/thumbs/82/82gYMO.jpg" {
		t.Errorf("PrefixCoverURL(small_covers) = %q，应改写为 thumbs", got)
	}
	if StaticCoverURL(small) != "https://c0.jdbstatic.com/thumbs/82/82gYMO.jpg" {
		t.Error("StaticCoverURL 与 PrefixCoverURL 对 small_covers 的处理必须一致")
	}
	for _, prefix := range []string{"", "http://img.example.com", "https://u:p@img.example.com", "https://img.example.com?x=1"} {
		if got := PrefixCoverURL(prefix, enc); got != "" {
			t.Errorf("前缀 %q 应被拒绝，得到 %q", prefix, got)
		}
	}
}

func TestMissAVCoverURL(t *testing.T) {
	if got := MissAVCoverURL("ABF-384"); got != "https://fourhoi.com/abf-384/cover-n.jpg" {
		t.Errorf("MissAVCoverURL = %q", got)
	}
	if MissAVCoverURL("a/b") != "" || MissAVCoverURL("") != "" {
		t.Error("非法番号应返回空")
	}
}
