package javdb

import (
	"strconv"
	"strings"
	"time"

	"javdbjav/internal/code"
)

// Summary 是榜单或搜索条目的中间表示，由 server 层转成宿主的 MediaSummary。
type Summary struct {
	SourceID      string
	Title         string
	OriginalTitle string
	ReleaseDate   string
	PosterURL     string
	Code          string
	SourceURL     string
	Rank          int
}

// Entity 是演员、片商、标签的中间表示。
type Entity struct {
	SourceID  string
	Name      string
	Role      string // actor, studio, tag
	AvatarURL string
}

// Detail 是详情的中间表示。
type Detail struct {
	Summary
	Overview       string
	Year           *int
	RuntimeSeconds *int
	Rating         *float64
	RatingCount    int
	Entities       []Entity
	Covers         []string // 按优先级排序，已去重
	Extra          map[string]any
}

// SummaryOf 把榜单或搜索中的一条影片转成 Summary。无 ID 时返回 false。
// rank 为 0 表示由调用方按位置补。
func SummaryOf(m Movie, rank int, imagePrefix string) (Summary, bool) {
	id := m.Str("id")
	if id == "" {
		return Summary{}, false
	}
	number := m.Str("number")
	title := m.Str("title", "origin_title")
	if title == "" {
		title = number
	}
	if title == "" {
		return Summary{}, false
	}
	s := Summary{
		SourceID:      id,
		Title:         titleWithCode(title, number),
		OriginalTitle: m.Str("origin_title"),
		ReleaseDate:   normalizeDate(m.Str("release_date")),
		Code:          code.Display(code.Normalize(number)),
		Rank:          rank,
	}
	if covers := coverCandidates(m, id, imagePrefix, ""); len(covers) > 0 {
		s.PosterURL = covers[0]
	}
	return s, true
}

// DetailOf 把详情转成 Detail。listFallback 用于详情缺字段时用榜单列表字段兜底。
func DetailOf(m Movie, listFallback *Summary, imagePrefix, extraCover string) (Detail, bool) {
	id := m.Str("id")
	if id == "" && listFallback != nil {
		id = listFallback.SourceID
	}
	if id == "" {
		return Detail{}, false
	}
	number := m.Str("number")
	title := m.Str("title", "origin_title")
	if title == "" && listFallback != nil {
		title = listFallback.Title
	}
	if title == "" {
		title = number
	}
	if title == "" {
		return Detail{}, false
	}
	d := Detail{
		Summary: Summary{
			SourceID:      id,
			Title:         titleWithCode(title, number),
			OriginalTitle: m.Str("origin_title"),
			ReleaseDate:   normalizeDate(m.Str("release_date")),
			Code:          code.Display(code.Normalize(number)),
		},
		Overview: m.Str("summary"),
		Extra:    map[string]any{},
	}
	if listFallback != nil {
		if d.ReleaseDate == "" {
			d.ReleaseDate = listFallback.ReleaseDate
		}
		if d.Code == "" {
			d.Code = listFallback.Code
		}
		if d.OriginalTitle == "" {
			d.OriginalTitle = listFallback.OriginalTitle
		}
	}
	if len(d.ReleaseDate) >= 4 {
		if y, err := strconv.Atoi(d.ReleaseDate[:4]); err == nil && y >= 1900 && y <= 2100 {
			d.Year = &y
		}
	}
	// JavDB 的 duration 以分钟计，宿主要秒。
	if minutes, ok := m.Float("duration"); ok && minutes > 0 && minutes < 24*60 {
		seconds := int(minutes * 60)
		d.RuntimeSeconds = &seconds
	}
	// 评分量程在公开资料中没有确认（推测 5 分制）。只接受落在 0–5 的值并换算为宿主的
	// 10 分制，其余一律丢弃，宁可不给评分也不给错误评分。需联网实测后确认。
	if score, ok := m.Float("score"); ok && score >= 0 && score <= 5 {
		rating := score * 2
		d.Rating = &rating
	}
	if count, ok := m.Float("reviews_count"); ok && count >= 0 {
		d.RatingCount = int(count)
	}
	d.Entities = entitiesOf(m)
	d.Covers = coverCandidates(m, id, imagePrefix, extraCover)
	if d.Code != "" {
		d.Extra["code"] = d.Code
	}
	if maker := m.Str("maker_name"); maker != "" {
		d.Extra["maker"] = maker
	}
	if series := m.Str("series_name"); series != "" {
		d.Extra["series"] = series
	}
	if preview := m.Str("preview_video_url"); preview != "" {
		d.Extra["hasPreview"] = true
	}
	return d, true
}

func titleWithCode(title, number string) string {
	display := code.Display(code.Normalize(number))
	if display == "" || strings.Contains(strings.ToUpper(title), display) {
		return title
	}
	return display + " " + title
}

func normalizeDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.Format("2006-01-02")
	}
	if len(raw) >= 10 {
		if t, err := time.Parse("2006-01-02", raw[:10]); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

func entitiesOf(m Movie) []Entity {
	var out []Entity
	for _, a := range m.Objects("actors") {
		name := Movie(a).Str("name")
		if name == "" {
			continue
		}
		out = append(out, Entity{SourceID: Movie(a).Str("id"), Name: name, Role: "actor", AvatarURL: StaticCoverURL(Movie(a).Str("avatar_url"))})
	}
	if maker := m.Str("maker_name"); maker != "" {
		out = append(out, Entity{SourceID: m.Str("maker_id"), Name: maker, Role: "studio"})
	}
	for _, t := range m.Objects("tags") {
		name := Movie(t).Str("name")
		if name == "" {
			continue
		}
		out = append(out, Entity{SourceID: Movie(t).Str("id"), Name: name, Role: "tag"})
	}
	return out
}

// coverCandidates 按优先级返回去重后的封面地址：
// 1. 静态站改写（来自 cover_url、thumb_url，或用 ID 拼）；
// 2. web_image_prefix 拼出的同一张图；
// 3. extra（MissAV 封面），仅作最后兜底。
// 识别不出路径时不返回加密地址。
func coverCandidates(m Movie, id, imagePrefix, extra string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, key := range []string{"cover_url", "thumb_url"} {
		add(StaticCoverURL(m.Str(key)))
	}
	add(CoverFromID(id))
	if imagePrefix != "" {
		for _, key := range []string{"cover_url", "thumb_url"} {
			add(PrefixCoverURL(imagePrefix, m.Str(key)))
		}
	}
	add(extra)
	return out
}
