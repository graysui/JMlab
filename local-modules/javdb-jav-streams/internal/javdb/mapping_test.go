package javdb

import "testing"

func TestSummaryOf(t *testing.T) {
	m := Movie{"id": "NQ9Y6N", "number": "abc-123", "title": "某作品", "release_date": "2024-05-06",
		"cover_url": "https://tp-iu.cmastd.com/tok/covers/nq/NQ9Y6N.jpg"}
	s, ok := SummaryOf(m, 3, "")
	if !ok {
		t.Fatal("应当成功")
	}
	if s.SourceID != "NQ9Y6N" || s.Code != "ABC-123" || s.Rank != 3 || s.ReleaseDate != "2024-05-06" {
		t.Errorf("%+v", s)
	}
	if s.Title != "ABC-123 某作品" {
		t.Errorf("标题应带番号，得到 %q", s.Title)
	}
	if s.PosterURL != "https://c0.jdbstatic.com/covers/nq/NQ9Y6N.jpg" {
		t.Errorf("PosterURL = %q", s.PosterURL)
	}
}

func TestSummaryTitleNotDuplicatedWhenAlreadyContainsCode(t *testing.T) {
	s, _ := SummaryOf(Movie{"id": "A1", "number": "ABC-123", "title": "ABC-123 已含番号"}, 0, "")
	if s.Title != "ABC-123 已含番号" {
		t.Errorf("Title = %q", s.Title)
	}
}

func TestSummaryOfRejectsMissingIDOrTitle(t *testing.T) {
	if _, ok := SummaryOf(Movie{"number": "ABC-123", "title": "x"}, 0, ""); ok {
		t.Error("缺 ID 应失败")
	}
	if _, ok := SummaryOf(Movie{"id": "A1"}, 0, ""); ok {
		t.Error("缺标题和番号应失败")
	}
}

func TestSummaryNeverUsesEncryptedCover(t *testing.T) {
	// 路径无法识别，且 ID 非法 → 不得返回原加密地址。
	m := Movie{"id": "a", "number": "ABC-123", "title": "t", "cover_url": "https://tp-iu.cmastd.com/opaque/blob"}
	s, _ := SummaryOf(m, 0, "")
	if s.PosterURL != "" {
		t.Errorf("PosterURL = %q，应为空", s.PosterURL)
	}
}

func TestDetailOfMapsUnitsAndEntities(t *testing.T) {
	m := Movie{
		"id": "NQ9Y6N", "number": "ABC-123", "title": "某作品", "origin_title": "原题", "summary": "简介",
		"release_date": "2024-05-06", "duration": float64(120), "score": float64(4.0), "reviews_count": float64(33),
		"maker_id": "M1", "maker_name": "某片商", "series_name": "某系列", "preview_video_url": "https://x/p.m3u8",
		"actors":    []any{map[string]any{"id": "AC1", "name": "演员甲"}, map[string]any{"name": ""}},
		"tags":      []any{map[string]any{"id": "T1", "name": "标签甲"}},
		"cover_url": "https://tp-iu.cmastd.com/tok/covers/nq/NQ9Y6N.jpg",
	}
	d, ok := DetailOf(m, nil, "", "")
	if !ok {
		t.Fatal("应当成功")
	}
	if d.RuntimeSeconds == nil || *d.RuntimeSeconds != 7200 {
		t.Errorf("时长应为 7200 秒，得到 %v", d.RuntimeSeconds)
	}
	if d.Rating == nil || *d.Rating != 8.0 {
		t.Errorf("评分应换算为 10 分制 8.0，得到 %v", d.Rating)
	}
	if d.RatingCount != 33 {
		t.Errorf("RatingCount = %d", d.RatingCount)
	}
	if d.Year == nil || *d.Year != 2024 {
		t.Errorf("Year = %v", d.Year)
	}
	roles := map[string]int{}
	for _, e := range d.Entities {
		roles[e.Role]++
	}
	if roles["actor"] != 1 || roles["studio"] != 1 || roles["tag"] != 1 {
		t.Errorf("实体数量不对: %v", roles)
	}
	if d.Extra["code"] != "ABC-123" || d.Extra["hasPreview"] != true {
		t.Errorf("Extra = %v", d.Extra)
	}
}

func TestDetailFallsBackToListFields(t *testing.T) {
	// 详情接口只给了 ID，字段缺失时用榜单字段兜底，榜单任务不能整体失败。
	list := &Summary{SourceID: "NQ9Y6N", Title: "ABC-123 榜单标题", ReleaseDate: "2023-01-02", Code: "ABC-123"}
	d, ok := DetailOf(Movie{"id": "NQ9Y6N"}, list, "", "")
	if !ok {
		t.Fatal("兜底应当成功")
	}
	if d.SourceID != "NQ9Y6N" || d.Title == "" || d.ReleaseDate != "2023-01-02" {
		t.Errorf("%+v", d)
	}
}

func TestDetailRejectsOutOfRangeValues(t *testing.T) {
	m := Movie{"id": "A1", "number": "ABC-123", "title": "t", "duration": float64(99999), "score": float64(99), "release_date": "垃圾"}
	d, _ := DetailOf(m, nil, "", "")
	if d.RuntimeSeconds != nil || d.Rating != nil || d.Year != nil || d.ReleaseDate != "" {
		t.Errorf("越界值应被丢弃: %+v", d)
	}
}

func TestCoverPriorityAndDedup(t *testing.T) {
	m := Movie{"id": "NQ9Y6N", "cover_url": "https://tp-iu.cmastd.com/tok/covers/nq/NQ9Y6N.jpg"}
	covers := coverCandidates(m, "NQ9Y6N", "https://img.example.com", "https://fourhoi.com/abc-123/cover-n.jpg")
	if len(covers) < 3 {
		t.Fatalf("covers = %v", covers)
	}
	if covers[0] != "https://c0.jdbstatic.com/covers/nq/NQ9Y6N.jpg" {
		t.Errorf("首选应为静态站，得到 %q", covers[0])
	}
	if covers[len(covers)-1] != "https://fourhoi.com/abc-123/cover-n.jpg" {
		t.Errorf("MissAV 封面应在最后，得到 %q", covers[len(covers)-1])
	}
	seen := map[string]bool{}
	for _, c := range covers {
		if seen[c] {
			t.Errorf("重复封面 %q", c)
		}
		seen[c] = true
	}
}
