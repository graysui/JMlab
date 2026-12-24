// Package service 是 demo-catalog 学习模块：以 Internet Archive 公开 API
// 为真实数据源，演示 JMlab 复合模块协议。
//
// 它借鉴 TV 客户端常见的分层方式组织代码：
//   - catalog（分类榜单）对应 Rankings，走 archive.org advancedsearch
//   - search（搜索）对应 Search，同样走 advancedsearch
//   - detail（详情）对应 Detail，走 archive.org metadata
//   - episode picker（选集）对应 Discover：同一条目的多个视频文件即多个候选
//   - player（播放）对应 Resolve：返回 archive.org 下载直链，客户端直连
//
// 真实数据源带来的真实问题（虚构数据遇不到）：
//   - 下载地址 https://archive.org/download/{id}/{file} 会 302 到
//     ia*.us.archive.org，客户端必须跟随重定向并支持 Range 续播；
//   - 文件名常含空格与特殊字符，必须逐段 URL 转义；
//   - 海报域名 archive.org 必须在宿主 mediaAccess.allowedOrigins 中声明，
//     否则宿主拒绝抓取，客户端无封面；
//   - 搜索结果混有成人/垃圾条目，需要关键词过滤；
//   - 上游接口偶发慢或 5xx，需要超时、缓存与中文业务错误透传。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"javsites/pkg/cache"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
)

// apiBase 可在测试中替换为本地 fixture 服务。
var apiBase = "https://archive.org"

const (
	siteName     = "archive"
	browserUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	listCacheTTL = 30 * time.Minute
	metaCacheTTL = 30 * time.Minute
	maxListRows  = 48
)

// rankingQueries 是 3 个真实分类榜单的 advancedsearch 查询。
// 条件以实测有结果为准：feature_films 热门、1949 年前经典、动画集合。
var rankingQueries = map[string]string{
	"popular":   "collection:feature_films AND mediatype:movies",
	"classic":   "collection:feature_films AND mediatype:movies AND year:[1900 TO 1949]",
	"animation": "collection:animationandcartoons AND mediatype:movies",
}

var rankingNames = map[string]string{
	"popular":   "Archive 热门电影",
	"classic":   "Archive 经典老片",
	"animation": "Archive 动画",
}

// blockWords 过滤搜索结果中的成人/垃圾条目（按 identifier 与标题匹配）。
var blockWords = []string{"sex", "porn", "adult", "erotic", "nude", "xxx"}

func blocked(identifier, title string) bool {
	hay := strings.ToLower(identifier + " " + title)
	for _, w := range blockWords {
		if strings.Contains(hay, w) {
			return true
		}
	}
	return false
}

// doc 是 advancedsearch 返回的一条目录数据。
type doc struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Year       any    `json:"year"`
	Downloads  int64  `json:"downloads"`
}

func (d doc) year() int {
	switch v := d.Year.(type) {
	case float64:
		return int(v)
	case string:
		y, _ := strconv.Atoi(strings.TrimSpace(v))
		return y
	}
	return 0
}

// metaFile 是 metadata 接口返回的一个文件。
type metaFile struct {
	Name   string `json:"name"`
	Size   string `json:"size"`
	Format string `json:"format"`
	Length string `json:"length"`
}

func (f metaFile) sizeBytes() int64 {
	n, _ := strconv.ParseInt(f.Size, 10, 64)
	return n
}

func (f metaFile) durationSeconds() int {
	sec, _ := strconv.ParseFloat(f.Length, 64)
	return int(sec)
}

// metadata 是 metadata 接口的精简结构。
type metadata struct {
	Meta struct {
		Title       string `json:"title"`
		Date        string `json:"date"`
		Description any    `json:"description"`
		Creator     any    `json:"creator"`
	} `json:"metadata"`
	Files []metaFile `json:"files"`
}

func firstString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		if len(t) > 0 {
			if s, ok := t[0].(string); ok {
				return s
			}
		}
	}
	return ""
}

// Runtime 实现 jmlab.Runtime，持有 HTTP 客户端与 TTL 缓存。
type Runtime struct {
	client    *http.Client
	journal   *jmlab.Journal
	now       func() time.Time
	streamTTL time.Duration
	listCache *cache.TTL[[]doc]
	metaCache *cache.TTL[*metadata]
}

// Factory 是给 jmlab.NewServer 使用的 RuntimeFactory。
func Factory(raw map[string]any, _ *httpx.Governor, journal *jmlab.Journal) (string, jmlab.Runtime, error) {
	ttl := 120 * time.Minute
	if mins, ok := jmlab.ConfigNum(raw, "streamTtlMinutes"); ok && mins > 0 {
		ttl = time.Duration(mins * float64(time.Minute))
		if ttl < time.Minute {
			ttl = time.Minute
		}
		if ttl > 24*time.Hour {
			ttl = 24 * time.Hour
		}
	}
	return "archive\x00" + ttl.String(), &Runtime{
		client:    &http.Client{Timeout: 20 * time.Second},
		journal:   journal,
		now:       time.Now,
		streamTTL: ttl,
		listCache: cache.New[[]doc](64),
		metaCache: cache.New[*metadata](256),
	}, nil
}

func (r *Runtime) Close() {}

func (r *Runtime) Capabilities() jmlab.Capabilities {
	return jmlab.Capabilities{
		SupportedTypes:        []string{"movie"},
		SupportsSearch:        true,
		SupportsRankings:      true,
		SupportsStreams:       true,
		AvailableRankingTypes: []string{"popular", "classic", "animation"},
	}
}

// getJSON 请求 archive.org 并解码 JSON；失败转中文业务错误，
// 宿主不会把 BusinessError 计入模块熔断。
func (r *Runtime) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return jmlab.NewBusinessError("Internet Archive 暂时无法访问，请稍后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return jmlab.NewBusinessError(fmt.Sprintf("Internet Archive 返回 %d，请稍后重试", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return jmlab.NewBusinessError("读取 Internet Archive 响应失败")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return jmlab.NewBusinessError("解析 Internet Archive 响应失败")
	}
	return nil
}

// searchDocs 调 advancedsearch 并过滤垃圾条目，结果走 TTL 缓存。
func (r *Runtime) searchDocs(ctx context.Context, query string, rows int) ([]doc, error) {
	if rows <= 0 || rows > maxListRows {
		rows = 24
	}
	key := query + "\x00" + strconv.Itoa(rows)
	return r.listCache.Do(ctx, key, func(ctx context.Context) ([]doc, error) {
		params := url.Values{}
		params.Set("q", query)
		params.Add("fl[]", "identifier")
		params.Add("fl[]", "title")
		params.Add("fl[]", "year")
		params.Add("fl[]", "downloads")
		params.Add("sort[]", "downloads desc")
		// 多取一些，过滤后仍够一页。
		params.Set("rows", strconv.Itoa(rows*2))
		params.Set("output", "json")
		var payload struct {
			Response struct {
				Docs []doc `json:"docs"`
			} `json:"response"`
		}
		if err := r.getJSON(ctx, apiBase+"/advancedsearch.php?"+params.Encode(), &payload); err != nil {
			return nil, err
		}
		out := make([]doc, 0, rows)
		for _, d := range payload.Response.Docs {
			if d.Identifier == "" || blocked(d.Identifier, d.Title) {
				continue
			}
			out = append(out, d)
			if len(out) >= rows {
				break
			}
		}
		return out, nil
	}, func(_ []doc, err error) time.Duration {
		if err != nil {
			return time.Minute
		}
		return listCacheTTL
	})
}

// fetchMetadata 取条目详情与文件列表，走 TTL 缓存。
func (r *Runtime) fetchMetadata(ctx context.Context, identifier string) (*metadata, error) {
	return r.metaCache.Do(ctx, identifier, func(ctx context.Context) (*metadata, error) {
		var meta metadata
		u := apiBase + "/metadata/" + url.PathEscape(identifier)
		if err := r.getJSON(ctx, u, &meta); err != nil {
			return nil, err
		}
		if len(meta.Files) == 0 {
			return nil, jmlab.ErrNotFound
		}
		return &meta, nil
	}, func(_ *metadata, err error) time.Duration {
		if err != nil {
			return time.Minute
		}
		return metaCacheTTL
	})
}

func posterURL(identifier string) string {
	return apiBase + "/services/img/" + url.PathEscape(identifier)
}

func summary(d doc, rank int) jmlab.MediaSummary {
	s := jmlab.MediaSummary{
		SourceID:    d.Identifier,
		Title:       d.Title,
		ItemType:    "movie",
		PosterURL:   posterURL(d.Identifier),
		SourceURL:   apiBase + "/details/" + url.PathEscape(d.Identifier),
		ProviderIDs: map[string]string{siteName: d.Identifier},
		Rank:        rank,
	}
	if y := d.year(); y > 0 {
		s.ReleaseDate = fmt.Sprintf("%d-01-01", y)
	}
	return s
}

// Search 在 feature_films 与动画集合中按标题搜索。
func (r *Runtime) Search(ctx context.Context, req jmlab.SearchRequest) (jmlab.SearchResponse, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return jmlab.SearchResponse{Items: []jmlab.MediaSummary{}}, nil
	}
	query := fmt.Sprintf("(collection:feature_films OR collection:animationandcartoons) AND mediatype:movies AND title:(%s)", q)
	docs, err := r.searchDocs(ctx, query, req.PageSize)
	if err != nil {
		return jmlab.SearchResponse{}, err
	}
	items := make([]jmlab.MediaSummary, 0, len(docs))
	for _, d := range docs {
		items = append(items, summary(d, 0))
	}
	return jmlab.SearchResponse{Items: items, Total: len(items)}, nil
}

// Rankings 返回分类榜单（按下载量降序，近似 TV 客户端的分类小首页）。
func (r *Runtime) Rankings(ctx context.Context, req jmlab.RankingsRequest) (jmlab.RankingsResponse, error) {
	query, ok := rankingQueries[req.RankingType]
	if !ok {
		return jmlab.RankingsResponse{}, jmlab.NewBusinessError("未知榜单类型：" + req.RankingType)
	}
	docs, err := r.searchDocs(ctx, query, 24)
	if err != nil {
		return jmlab.RankingsResponse{}, err
	}
	items := make([]jmlab.MediaSummary, 0, len(docs))
	for i, d := range docs {
		items = append(items, summary(d, i+1))
	}
	period := req.Period
	if period == "" {
		period = "all"
	}
	return jmlab.RankingsResponse{
		RankingType: req.RankingType,
		Period:      period,
		ObservedAt:  r.now().UTC().Format(time.RFC3339),
		Items:       items,
	}, nil
}

// Detail 返回条目详情；海报走 archive.org 官方图片服务。
func (r *Runtime) Detail(ctx context.Context, req jmlab.DetailRequest) (jmlab.MediaDetail, error) {
	id := req.SourceID
	if id == "" {
		id = req.ProviderIDs[siteName]
	}
	meta, err := r.fetchMetadata(ctx, id)
	if err != nil {
		return jmlab.MediaDetail{}, err
	}
	detail := jmlab.MediaDetail{
		SourceID:    id,
		ItemType:    "movie",
		Title:       meta.Meta.Title,
		Overview:    firstString(meta.Meta.Description),
		SourceURL:   apiBase + "/details/" + url.PathEscape(id),
		IsAdult:     false,
		ProviderIDs: map[string]string{siteName: id},
		Images:      []jmlab.Image{{Type: "poster", URL: posterURL(id), Priority: 1}},
	}
	if len(meta.Meta.Date) >= 4 {
		if y, err := strconv.Atoi(meta.Meta.Date[:4]); err == nil && y > 0 {
			detail.ProductionYear = &y
			detail.ReleaseDate = fmt.Sprintf("%d-01-01", y)
		}
	}
	if creator := firstString(meta.Meta.Creator); creator != "" {
		detail.Entities = []jmlab.Entity{{Name: creator, Role: "director"}}
	}
	if files := playableFiles(meta.Files); len(files) > 0 {
		if sec := files[0].durationSeconds(); sec > 0 {
			detail.RuntimeSeconds = &sec
		}
	}
	return detail, nil
}

// playableFiles 选可播放视频文件：优先原始 mp4，其次派生 mp4，再 ogv/mkv；
// 同类按体积降序（通常清晰度更高）。跳过样本与预告片段。
func playableFiles(files []metaFile) []metaFile {
	var mp4, derived, other []metaFile
	for _, f := range files {
		name := strings.ToLower(f.Name)
		if strings.Contains(name, "_sample") || strings.Contains(name, "trailer") {
			continue
		}
		switch {
		case strings.HasSuffix(name, ".ia.mp4"):
			derived = append(derived, f)
		case strings.HasSuffix(name, ".mp4"):
			mp4 = append(mp4, f)
		case strings.HasSuffix(name, ".ogv") || strings.HasSuffix(name, ".mkv") || strings.HasSuffix(name, ".webm"):
			other = append(other, f)
		}
	}
	bySize := func(list []metaFile) {
		sort.Slice(list, func(i, j int) bool { return list[i].sizeBytes() > list[j].sizeBytes() })
	}
	bySize(mp4)
	bySize(derived)
	bySize(other)
	out := append(mp4, derived...)
	return append(out, other...)
}

// streamPayload 是 Discover 与 Resolve 之间传递的候选上下文。
type streamPayload struct {
	ID   string `json:"id"`
	File string `json:"file"`
}

// Discover 列出可播放文件候选（多文件即多清晰度/版本，类似选集）。
func (r *Runtime) Discover(ctx context.Context, req jmlab.DiscoverRequest) (jmlab.DiscoverResponse, error) {
	id := req.ProviderIDs[siteName]
	if id == "" {
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
	}
	meta, err := r.fetchMetadata(ctx, id)
	if err != nil {
		return jmlab.DiscoverResponse{}, err
	}
	files := playableFiles(meta.Files)
	candidates := make([]jmlab.StreamCandidate, 0, len(files))
	for i, f := range files {
		payload, _ := json.Marshal(streamPayload{ID: id, File: f.Name})
		label := f.Name
		if i == 0 {
			label = "正片 · " + f.Name
		}
		cand := jmlab.StreamCandidate{
			CandidateID:      fmt.Sprintf("%s:%d", id, i),
			Label:            label,
			Protocol:         "http",
			EncryptedPayload: string(payload),
		}
		if sec := f.durationSeconds(); sec > 0 || f.sizeBytes() > 0 {
			md := &jmlab.MediaMetadata{Container: containerOf(f.Name)}
			if sec > 0 {
				md.DurationSeconds = &sec
			}
			if size := f.sizeBytes(); size > 0 {
				md.SizeBytes = &size
			}
			cand.Media = md
		}
		candidates = append(candidates, cand)
	}
	return jmlab.DiscoverResponse{Candidates: candidates}, nil
}

func containerOf(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".mp4"):
		return "mp4"
	case strings.HasSuffix(lower, ".mkv"):
		return "mkv"
	case strings.HasSuffix(lower, ".webm"):
		return "webm"
	case strings.HasSuffix(lower, ".ogv"):
		return "ogg"
	}
	return ""
}

// downloadURL 拼下载直链；文件名逐段转义（空格、括号等）。
// 该地址会 302 到 ia*.us.archive.org，客户端直连跟随重定向即可，
// 且支持 Range，续播与拖动都正常。
func downloadURL(id, file string) string {
	parts := strings.Split(file, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return apiBase + "/download/" + url.PathEscape(id) + "/" + strings.Join(parts, "/")
}

// Resolve 返回直连下载地址。默认直连：流量不经宿主。
func (r *Runtime) Resolve(_ context.Context, req jmlab.ResolveRequest) (jmlab.ResolvedStream, error) {
	var p streamPayload
	if err := json.Unmarshal([]byte(req.EncryptedPayload), &p); err != nil || p.ID == "" || p.File == "" {
		return jmlab.ResolvedStream{}, jmlab.NewBusinessError("候选信息无效，请重新打开详情页")
	}
	return jmlab.ResolvedStream{
		StreamURL:       downloadURL(p.ID, p.File),
		Protocol:        "http",
		RequiredHeaders: map[string]string{"User-Agent": browserUA},
		DirectPlay:      true,
		RequiresProxy:   false,
		ExpiresAt:       r.now().Add(r.streamTTL).UTC().Format(time.RFC3339),
	}, nil
}

// Probe 对下载地址发 Range 请求验证可达（跟随 302，期望 206/200）。
func (r *Runtime) Probe(ctx context.Context, req jmlab.ProbeRequest) (jmlab.ProbeResponse, error) {
	var p streamPayload
	if err := json.Unmarshal([]byte(req.EncryptedPayload), &p); err != nil || p.ID == "" {
		return jmlab.ProbeResponse{Healthy: false, Error: "候选信息无效"}, nil
	}
	start := r.now()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL(p.ID, p.File), nil)
	if err != nil {
		return jmlab.ProbeResponse{Healthy: false, Error: err.Error()}, nil
	}
	httpReq.Header.Set("User-Agent", browserUA)
	httpReq.Header.Set("Range", "bytes=0-1023")
	resp, err := r.client.Do(httpReq)
	if err != nil {
		return jmlab.ProbeResponse{Healthy: false, DurationMS: time.Since(start).Milliseconds(), Error: err.Error()}, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return jmlab.ProbeResponse{
		Healthy:    resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent,
		StatusCode: resp.StatusCode,
		DurationMS: time.Since(start).Milliseconds(),
	}, nil
}

// Action 实现 manifest 里声明的 check / logs 两个只读动作。
func (r *Runtime) Action(ctx context.Context, actionID string, _ jmlab.ActionRequest) (jmlab.ActionResult, error) {
	switch actionID {
	case "check":
		docs, err := r.searchDocs(ctx, rankingQueries["popular"], 5)
		if err != nil {
			return jmlab.ActionResult{
				Message: "Internet Archive 连接异常",
				Items:   []map[string]any{{"item": "advancedsearch", "status": "失败", "detail": err.Error()}},
			}, nil
		}
		items := []map[string]any{
			{"item": "advancedsearch", "status": "正常", "detail": fmt.Sprintf("热门榜样本 %d 条", len(docs))},
		}
		if len(docs) > 0 {
			meta, err := r.fetchMetadata(ctx, docs[0].Identifier)
			if err != nil {
				items = append(items, map[string]any{"item": "metadata", "status": "失败", "detail": err.Error()})
			} else {
				files := playableFiles(meta.Files)
				items = append(items, map[string]any{
					"item":   "metadata",
					"status": "正常",
					"detail": fmt.Sprintf("样本 %s 可播放文件 %d 个", docs[0].Identifier, len(files)),
				})
			}
		}
		return jmlab.ActionResult{Message: "Internet Archive 连接正常", Items: items}, nil
	case "logs":
		if r.journal == nil {
			return jmlab.ActionResult{Message: "暂无日志"}, nil
		}
		return r.journal.Result(), nil
	default:
		return jmlab.ActionResult{}, jmlab.NewBusinessError("未知动作：" + actionID)
	}
}
