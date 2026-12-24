package code

import "testing"

func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ABC-123", "abc-123"},
		{"abc-123", "abc-123"},
		{"  ABC-123  ", "abc-123"},
		{"ABC-123-C", "abc-123"},
		{"ABC-123-UC", "abc-123"},
		{"ABC-123-U", "abc-123"},
		{"SONE-543-chinese-subtitle", "sone-543"},
		{"sone-543-uncensored-leak", "sone-543"},
		{"abc_123", "abc-123"},
		{"mdhg0020", "mdhg-0020"},
		{"mcy0244", "mcy-0244"},
		{"092014_887", "092014-887"},
		{"heyzo-3960", "heyzo-3960"},
		{"FC2-PPV-1234567", "fc2-ppv-1234567"},
		{"fc2 ppv 1234567", "fc2-ppv-1234567"},
		// 反例：短后缀只剥离末尾独立段，不能吃掉番号本体。
		{"MIDC-123", "midc-123"},
		{"STARS-001", "stars-001"},
		// 数字之后的未知尾巴不参与比较，只取“前缀-数字”。
		{"ABC-123-CD", "abc-123"},
		{"", ""},
		{"没有番号的标题", ""},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestExtractFromTitleAndSlug(t *testing.T) {
	cases := []struct{ in, want string }{
		{"SONE-543 某某作品标题", "sone-543"},
		{"【中文字幕】IPX-247 标题", "ipx-247"},
		{"sone-543-chinese-subtitle", "sone-543"},
		{"sone-543-chinese-subtitles", "sone-543"},
		{"abf-384", "abf-384"},
		{"new", ""},
		{"chinese-subtitle", ""},
	}
	for _, c := range cases {
		if got := Extract(c.in); got != c.want {
			t.Errorf("Extract(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSameRejectsDifferentAndUnknown(t *testing.T) {
	if !Same("ABC-123-C", "abc-123-chinese-subtitle") {
		t.Error("同一番号的不同版本后缀应当相等")
	}
	if Same("ABC-123", "ABC-124") {
		t.Error("不同番号不应相等")
	}
	if Same("ABC-123", "没有番号") || Same("", "") {
		t.Error("无法识别的文本不应相等")
	}
}

func TestSlugOf(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://missav.ai/cn/sone-543-chinese-subtitle", "sone-543-chinese-subtitle"},
		{"https://missav.ai/dm1151/092014_887/", "092014_887"},
		{"https://jable.tv/videos/ipx-247/", "ipx-247"},
	}
	for _, c := range cases {
		if got := SlugOf(c.in); got != c.want {
			t.Errorf("SlugOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
