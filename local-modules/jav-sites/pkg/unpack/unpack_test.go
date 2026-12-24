package unpack

import (
	"strings"
	"testing"
)

func TestUnpackAll(t *testing.T) {
	script := `eval(function(p,a,c,k,e,d){e=function(c){return c};while(c--){if(k[c]){p=p.replace(new RegExp('\\b'+e(c)+'\\b','g'),k[c])}}return p}('0 1=\'2://3.4/5/6.7\';',8,8,'var|source|https|surrit|com|uuid-1|playlist|m3u8'.split('|'),0,{}))`
	got, ok := First(script)
	if !ok {
		t.Fatal("unpack 失败")
	}
	want := `var source='https://surrit.com/uuid-1/playlist.m3u8';`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// 验证转义与多清晰度文本还原
	escaped := `eval(function(p,a,c,k,e,d){return p}('0 1=\'2:\/\/3.4\/5\/6\/7.8\';0 9=\'2:\/\/3.4\/5\/a\/7.8\';',11,11,'const|s1|https|surrit|com|u1|1080p|video|m3u8|s2|720p'.split('|')))`
	out := All(escaped)
	if len(out) != 1 || !strings.Contains(out[0], "https://surrit.com/u1/1080p/video.m3u8") || !strings.Contains(out[0], "https://surrit.com/u1/720p/video.m3u8") {
		t.Fatalf("escaped unpack unexpected: %v", out)
	}
}
