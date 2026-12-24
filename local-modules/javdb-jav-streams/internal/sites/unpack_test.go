package sites

import (
	"strconv"
	"strings"
	"testing"
)

// pack 按 Dean Edwards 打包器的规则构造测试脚本：把 payload 里每个出现过的单词替换成
// 它在词表中的序号（按 base 进制编码），词表用 | 连接。
func pack(payload string, base int) string {
	seen := map[string]int{}
	var words []string
	packed := wordRe.ReplaceAllStringFunc(payload, func(w string) string {
		idx, ok := seen[w]
		if !ok {
			idx = len(words)
			seen[w] = idx
			words = append(words, w)
		}
		return toBase(idx, base)
	})
	return "eval(function(p,a,c,k,e,d){while(c--)if(k[c])p=p.replace(new RegExp('\\\\b'+e(c)+'\\\\b','g'),k[c]);return p}('" +
		packed + "'," + strconv.Itoa(base) + "," + strconv.Itoa(len(words)) + ",'" + strings.Join(words, "|") + "'.split('|'),0,{}))"
}

func TestUnpackRoundTrip(t *testing.T) {
	payload := `var source='https://surrit.com/abc/playlist.m3u8';var other=1;player.src(source)`
	for _, base := range []int{10, 36, 62} {
		got, ok := Unpack(pack(payload, base))
		if !ok {
			t.Fatalf("base %d：解包失败", base)
		}
		if got != payload {
			t.Errorf("base %d：\n got  %q\n want %q", base, got, payload)
		}
	}
}

func TestToBaseMatchesPackerEncoding(t *testing.T) {
	cases := []struct {
		n, base int
		want    string
	}{
		{0, 62, "0"}, {9, 62, "9"}, {10, 62, "a"}, {35, 62, "z"},
		{36, 62, "A"}, {61, 62, "Z"}, {62, 62, "10"}, {63, 62, "11"},
		{35, 36, "z"}, {36, 36, "10"},
	}
	for _, c := range cases {
		if got := toBase(c.n, c.base); got != c.want {
			t.Errorf("toBase(%d,%d) = %q, want %q", c.n, c.base, got, c.want)
		}
	}
}

func TestUnpackRejectsMalformedParameters(t *testing.T) {
	cases := map[string]string{
		"进制为 1 会死循环": `eval(function(p,a,c,k,e,d){}('0',1,1,'x'.split('|'),0,{}))`,
		"进制为 0":      `eval(function(p,a,c,k,e,d){}('0',0,1,'x'.split('|'),0,{}))`,
		"进制超过 62":    `eval(function(p,a,c,k,e,d){}('0',99,1,'x'.split('|'),0,{}))`,
		"数量过大会无界分配":  `eval(function(p,a,c,k,e,d){}('0',36,9999999,'x'.split('|'),0,{}))`,
		"不是打包脚本":     `var a = 1;`,
		"空输入":        ``,
	}
	for name, script := range cases {
		if _, ok := Unpack(script); ok {
			t.Errorf("%s：应被拒绝", name)
		}
	}
}

func TestUnpackKeepsUnmappedWords(t *testing.T) {
	// 词表缺项时保留原词，而不是丢弃。
	script := `eval(function(p,a,c,k,e,d){}('0 1 zz',36,2,'hello|'.split('|'),0,{}))`
	got, ok := Unpack(script)
	if !ok || !strings.HasPrefix(got, "hello ") {
		t.Fatalf("got %q ok=%v", got, ok)
	}
}
