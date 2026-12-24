package jable

import (
	"strings"
	"testing"
)

// 脱敏截取的列表卡片结构（标题/番号/封面均为虚构）。
const listingFixture = `<html><body>
<div class="row gutter-20">
<div class="col-6 col-sm-4 col-lg-3">
<div class="video-img-box mb-e-20">
<div class="img-box cover-md">
<a href="https://jable.tv/videos/abc-123/">
<img class="lazyload" src="https://assets.example.com/placeholder-md.jpg" data-src="https://assets.example.com/contents/1/320x180/1.jpg">
<div class="absolute-bottom-right"><span class="label">2:15:31</span></div>
</a>
</div>
<div class="detail">
<h6 class="title"><a href="https://jable.tv/videos/abc-123/">ABC-123 示例标题</a></h6>
<p class="sub-title">1 234</p>
</div>
</div>
</div>
<div class="col-6 col-sm-4 col-lg-3">
<div class="video-img-box mb-e-20">
<div class="img-box cover-md">
<a href="https://jable.tv/videos/def-456/">
<span class="ribbon-top-left">會員</span>
<img class="lazyload" data-src="https://assets.example.com/contents/2/320x180/1.jpg">
</a>
</div>
<div class="detail">
<h6 class="title"><a href="https://jable.tv/videos/def-456/">DEF-456 会员专享</a></h6>
</div>
</div>
</div>
</div>
<ul class="pagination"><li class="page-item"><a class="page-link" href="/hot/2/">02</a></li>
<li class="page-item"><a class="page-link" href="/hot/9/">09</a></li></ul>
</body></html>`

// 脱敏截取的详情页结构（流地址为虚构域名）。
const detailFixture = `<html><head>
<meta property="og:title" content="ABC-123 示例标题">
<meta property="og:image" content="https://assets.example.com/contents/1/preview.jpg">
<meta property="og:description" content="示例简介">
</head><body>
<script>var hlsUrl = 'https://cdn.example.com/stream/abc-123/video.m3u8?token=fixture';</script>
<div class="models">
<a class="model" href="https://jable.tv/models/example-model/">
<img class="avatar rounded-circle" src="https://assets.example.com/models/1.jpg" title="示例演员">
</a>
</div>
<h5 class="tags h6-md">
<a href="https://jable.tv/categories/chinese-subtitle/" class="cat">中文字幕</a>
<a href="https://jable.tv/tags/example/">示例标签</a>
<a href="https://jable.tv/videos/xyz-789/">XYZ-789 相关推荐不应成为实体</a>
</h5>
</body></html>`

func TestParseListing(t *testing.T) {
	res := ParseListing(listingFixture, "https", "jable.tv", 1)
	if len(res.Items) != 1 {
		t.Fatalf("items=%d, want 1 (会员专享应跳过)", len(res.Items))
	}
	card := res.Items[0]
	if card.Slug != "abc-123" || card.WorkCode != "ABC-123" {
		t.Fatalf("slug/code = %q/%q", card.Slug, card.WorkCode)
	}
	if !strings.Contains(card.Title, "示例标题") || card.Duration != "2:15:31" {
		t.Fatalf("title/duration = %q/%q", card.Title, card.Duration)
	}
	if card.CoverURL != "https://assets.example.com/contents/1/320x180/1.jpg" {
		t.Fatalf("cover = %q", card.CoverURL)
	}
	if res.TotalPages != 9 {
		t.Fatalf("totalPages=%d, want 9", res.TotalPages)
	}
}

func TestParseDetail(t *testing.T) {
	d, err := ParseDetail(detailFixture, "https", "jable.tv", "abc-123")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "ABC-123 示例标题" || d.WorkCode != "ABC-123" {
		t.Fatalf("title/code = %q/%q", d.Title, d.WorkCode)
	}
	if !strings.HasPrefix(d.StreamURL, "https://cdn.example.com/") {
		t.Fatalf("stream = %q", d.StreamURL)
	}
	if !d.ChineseSub || !d.Editions.ChineseSub {
		t.Fatal("中字分类链接应判定 ChineseSub")
	}
	var actor, tag bool
	for _, e := range d.Entities {
		if e.Role == "actor" && e.Name == "示例演员" && e.AvatarURL != "" {
			actor = true
		}
		if e.Role == "tag" && e.Name == "示例标签" {
			tag = true
		}
	}
	for _, e := range d.Entities {
		if e.Role == "" {
			t.Fatalf("不应有空角色实体: %+v", d.Entities)
		}
	}
	if !actor || !tag {
		t.Fatalf("entities = %+v", d.Entities)
	}
}

func TestValidSlug(t *testing.T) {
	if _, ok := ValidSlug("abc-123"); !ok {
		t.Fatal("abc-123 应有效")
	}
	for _, bad := range []string{"", "hot", "../etc", "ABC 123", "-abc"} {
		if _, ok := ValidSlug(bad); ok {
			t.Fatalf("%q 应无效", bad)
		}
	}
}

func TestCategories(t *testing.T) {
	if len(Categories) != 5 || len(RankingIDs()) != 5 {
		t.Fatalf("categories=%d", len(Categories))
	}
	if c, ok := CategoryByID("chinese-subtitle"); !ok || c.Path != "/categories/chinese-subtitle/" {
		t.Fatalf("chinese-subtitle = %+v", c)
	}
}
