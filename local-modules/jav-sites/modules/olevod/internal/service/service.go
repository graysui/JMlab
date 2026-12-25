// Package service 实现 javsites 仓库中欧乐影院（olevod）JMlab 复合模块协议适配。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"javsites/modules/olevod/internal/olevod"
	"javsites/pkg/cache"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
)

const (
	siteName         = "olevod"
	defaultStreamTTL = 120 * time.Minute
	minStreamTTL     = time.Minute
	maxStreamTTL     = 24 * time.Hour
	detailCacheTTL   = 5 * time.Minute
	summaryCacheTTL  = 30 * time.Minute
	rankingPageSize  = 48
	maxRankingPages  = 2
	maxRankingItems  = 250
	maxCandidates    = 100
	vipMessage       = "此视频需要欧乐 VIP 账号登录后播放，当前模块仅支持公开片源"
)

// Config 是单次请求的不可变欧乐模块配置。
type Config struct {
	Proxy     string
	StreamTTL time.Duration
}

// ParseConfig 从 X-JMlab-Module-Config 解码业务配置。
func ParseConfig(raw map[string]any) Config {
	cfg := Config{
		Proxy:     jmlab.ConfigStr(raw, "upstreamProxy"),
		StreamTTL: defaultStreamTTL,
	}
	if mins, ok := jmlab.ConfigNum(raw, "streamTtlMinutes"); ok && mins > 0 {
		d := time.Duration(mins * float64(time.Minute))
		if d < minStreamTTL {
			d = minStreamTTL
		}
		if d > maxStreamTTL {
			d = maxStreamTTL
		}
		cfg.StreamTTL = d
	}
	return cfg
}

// Fingerprint 返回配置指纹，用于 Runtime 缓存隔离。
func (c Config) Fingerprint() string {
	return c.Proxy + "\x00" + c.StreamTTL.String()
}

// streamPayload 是 Discover 与 Resolve 之间传递的稳定引用，不保存会过期的流地址。
type streamPayload struct {
	Site  string `json:"s"`
	ID    int64  `json:"id"`
	Index int    `json:"idx"`
	Title string `json:"title,omitempty"`
}

type cachedSummary struct {
	summary jmlab.MediaSummary
	expires time.Time
}

// Runtime 实现 jmlab.Runtime。
type Runtime struct {
	cfg     Config
	client  *olevod.Client
	journal *jmlab.Journal
	now     func() time.Time

	detailCache *cache.TTL[*olevod.Detail]

	mu         sync.Mutex
	summaries  map[string]cachedSummary
	pageCounts map[string]int // rankingType|period -> 上一页条数，用于跨页顺延 rank
}

// Factory 是给 jmlab.NewServer 使用的 RuntimeFactory。
func Factory(raw map[string]any, governor *httpx.Governor, journal *jmlab.Journal) (string, jmlab.Runtime, error) {
	cfg := ParseConfig(raw)
	hc, err := httpx.New(httpx.Options{
		Proxy:   cfg.Proxy,
		Timeout: 10 * time.Second,
		Browser: false,
	})
	if err != nil {
		return "", nil, err
	}
	var wrapped httpx.Client = hc
	if governor != nil {
		wrapped = governor.Wrap(siteName, hc)
	}
	rt := NewRuntime(cfg, olevod.NewClient(wrapped, olevod.DefaultAPIBase), journal)
	return cfg.Fingerprint(), rt, nil
}

// NewRuntime 创建绑定到指定客户端的 Runtime（也便于离线测试注入夹具客户端）。
func NewRuntime(cfg Config, client *olevod.Client, journal *jmlab.Journal) *Runtime {
	if cfg.StreamTTL <= 0 {
		cfg.StreamTTL = defaultStreamTTL
	}
	return &Runtime{
		cfg:         cfg,
		client:      client,
		journal:     journal,
		now:         time.Now,
		detailCache: cache.New[*olevod.Detail](1024),
		summaries:   map[string]cachedSummary{},
		pageCounts:  map[string]int{},
	}
}

// Close 释放 Runtime；当前不持有后台任务。
func (r *Runtime) Close() {}

// Capabilities 声明本模块实现的协议能力。
func (r *Runtime) Capabilities() jmlab.Capabilities {
	return jmlab.Capabilities{
		SupportedTypes:        []string{"movie"},
		SupportsSearch:        true,
		SupportsRankings:      true,
		SupportsStreams:       true,
		AvailableRankingTypes: olevod.RankingIDs(),
	}
}

func parseVodID(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseYear(raw string) int {
	v := strings.TrimSpace(raw)
	if len(v) < 4 {
		return 0
	}
	y, err := strconv.Atoi(v[:4])
	if err != nil || y < 1900 || y > 2100 {
		return 0
	}
	return y
}

// cleanText 去掉上游简介中的 HTML 标签并还原常见实体。
func cleanText(raw string) string {
	var b strings.Builder
	inTag := false
	for _, r := range raw {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	text := stdhtml.UnescapeString(b.String())
	text = strings.ReplaceAll(text, "\u00a0", " ")
	return strings.TrimSpace(text)
}

func splitNames(raw string) []string {
	parts := strings.Split(raw, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		name := strings.TrimSpace(p)
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// Search 搜索点播影片。
func (r *Runtime) Search(ctx context.Context, req jmlab.SearchRequest) (jmlab.SearchResponse, error) {
	if req.ItemType != "" && req.ItemType != "movie" {
		return jmlab.SearchResponse{Items: []jmlab.MediaSummary{}, Total: 0}, nil
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	size := req.PageSize
	if size < 1 || size > 48 {
		size = 20
	}
	res, err := r.client.Search(ctx, req.Query, page, size)
	if err != nil {
		return jmlab.SearchResponse{}, mapError(err)
	}
	items := make([]jmlab.MediaSummary, 0, len(res.Items))
	for _, card := range res.Items {
		s := r.cardToSummary(ctx, card, 0)
		if s.SourceID == "" {
			continue
		}
		r.putSummary(s)
		items = append(items, s)
	}
	return jmlab.SearchResponse{Items: items, Total: res.Total}, nil
}

// Rankings 返回分类榜单，数据来自点播筛选接口。
func (r *Runtime) Rankings(ctx context.Context, req jmlab.RankingsRequest) (jmlab.RankingsResponse, error) {
	spec, ok := olevod.RankingByID(req.RankingType)
	if !ok {
		return jmlab.RankingsResponse{}, jmlab.NewBusinessError("不支持的欧乐榜单类型")
	}
	period := req.Period
	if period == "" {
		period = "all"
	}
	if period != "all" {
		return jmlab.RankingsResponse{}, jmlab.NewBusinessError("不支持的欧乐榜单周期")
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	if page > maxRankingPages {
		return jmlab.RankingsResponse{
			RankingType: spec.ID,
			Period:      period,
			ObservedAt:  r.now().UTC().Format(time.RFC3339),
			Items:       []jmlab.MediaSummary{},
		}, nil
	}
	res, err := r.client.Browse(ctx, olevod.Filter{
		Category:   spec.Category,
		Area:       "0",
		Year:       "0",
		Type:       0,
		Initial:    "0",
		Membership: 3,
		Sort:       spec.Sort,
	}, page, rankingPageSize)
	if err != nil {
		return jmlab.RankingsResponse{}, mapError(err)
	}
	key := spec.ID + "|" + period
	offset := 0
	r.mu.Lock()
	if page == 1 {
		r.pageCounts[key] = len(res.Items)
	} else {
		offset = r.pageCounts[key]
		if offset == 0 {
			offset = (page - 1) * rankingPageSize
		}
	}
	r.mu.Unlock()
	items := make([]jmlab.MediaSummary, 0, len(res.Items))
	for i, card := range res.Items {
		rank := offset + i + 1
		if rank > maxRankingItems {
			break
		}
		s := r.cardToSummary(ctx, card, rank)
		if s.SourceID == "" {
			continue
		}
		r.putSummary(s)
		items = append(items, s)
	}
	return jmlab.RankingsResponse{
		RankingType: spec.ID,
		Period:      period,
		ObservedAt:  r.now().UTC().Format(time.RFC3339),
		Items:       items,
	}, nil
}

// Detail 返回影片详情。上游详情失败时用列表摘要兜底，保证榜单导入不会因单条抖动整体失败。
func (r *Runtime) Detail(ctx context.Context, req jmlab.DetailRequest) (jmlab.MediaDetail, error) {
	raw := strings.TrimSpace(req.SourceID)
	if raw == "" {
		raw = req.ProviderIDs[siteName]
	}
	id, ok := parseVodID(raw)
	if !ok {
		return jmlab.MediaDetail{}, jmlab.ErrNotFound
	}
	detail, err := r.fetchDetailCached(ctx, id)
	if err != nil {
		if fallback, ok := r.getSummary(strconv.FormatInt(id, 10)); ok {
			return summaryToFallbackDetail(fallback), nil
		}
		return jmlab.MediaDetail{}, mapError(err)
	}
	return r.detailToJMlab(ctx, detail), nil
}

// Discover 仅解析本模块自己入库的影片（providerIds.olevod），剧集各集作为独立候选。
func (r *Runtime) Discover(ctx context.Context, req jmlab.DiscoverRequest) (jmlab.DiscoverResponse, error) {
	id, ok := parseVodID(req.ProviderIDs[siteName])
	if !ok {
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
	}
	detail, err := r.fetchDetailCached(ctx, id)
	if err != nil {
		return jmlab.DiscoverResponse{}, mapError(err)
	}
	playable := make([]olevod.Episode, 0, len(detail.URLs))
	for _, ep := range detail.URLs {
		if olevod.NormalizeStreamURL(ep.URL) != "" {
			playable = append(playable, ep)
		}
	}
	if len(playable) == 0 {
		if needsVIP(detail) {
			return jmlab.DiscoverResponse{}, jmlab.NewBusinessError(vipMessage)
		}
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
	}
	if len(playable) > maxCandidates {
		playable = playable[:maxCandidates]
	}
	single := len(playable) == 1
	seen := map[int]bool{}
	candidates := make([]jmlab.StreamCandidate, 0, len(playable))
	for i, ep := range playable {
		idx := int(ep.Index)
		if idx <= 0 {
			idx = i + 1
		}
		if seen[idx] {
			continue
		}
		seen[idx] = true
		streamURL := olevod.NormalizeStreamURL(ep.URL)
		protocol := "http"
		if strings.Contains(strings.ToLower(streamURL), ".m3u8") {
			protocol = "hls"
		}
		title := strings.TrimSpace(ep.Title)
		label := title
		if single {
			if label == "" {
				label = "正片"
			}
		} else if title != "" {
			label = fmt.Sprintf("第%d集 · %s", i+1, title)
		} else {
			label = fmt.Sprintf("第%d集", i+1)
		}
		payload, _ := json.Marshal(streamPayload{
			Site:  siteName,
			ID:    int64(detail.ID),
			Index: idx,
			Title: title,
		})
		candidates = append(candidates, jmlab.StreamCandidate{
			CandidateID:      fmt.Sprintf("%s:%d:ep:%d", siteName, int64(detail.ID), idx),
			Label:            label,
			Protocol:         protocol,
			IsPreview:        false,
			EncryptedPayload: string(payload),
		})
	}
	return jmlab.DiscoverResponse{Candidates: candidates}, nil
}

// Resolve 用候选中的稳定引用重新读取详情并返回当前有效的新鲜直连地址。
func (r *Runtime) Resolve(ctx context.Context, req jmlab.ResolveRequest) (jmlab.ResolvedStream, error) {
	var p streamPayload
	if err := json.Unmarshal([]byte(req.EncryptedPayload), &p); err != nil ||
		p.Site != siteName || p.ID <= 0 || p.Index <= 0 {
		return jmlab.ResolvedStream{}, jmlab.NewBusinessError("播放候选无效，请重新打开详情页")
	}
	detail, err := r.fetchDetailCached(ctx, p.ID)
	if err != nil {
		return jmlab.ResolvedStream{}, mapError(err)
	}
	var picked *olevod.Episode
	for i := range detail.URLs {
		if int(detail.URLs[i].Index) == p.Index {
			picked = &detail.URLs[i]
			break
		}
	}
	if picked == nil {
		return jmlab.ResolvedStream{}, jmlab.NewBusinessError("播放源已更新，请重新获取播放源")
	}
	streamURL := olevod.NormalizeStreamURL(picked.URL)
	if streamURL == "" {
		if bool(picked.Vip) || bool(detail.Vip) {
			return jmlab.ResolvedStream{}, jmlab.NewBusinessError(vipMessage)
		}
		return jmlab.ResolvedStream{}, jmlab.NewBusinessError("当前播放源暂不可用，请稍后重试")
	}
	if !strings.HasPrefix(streamURL, "https://") && !strings.HasPrefix(streamURL, "http://") {
		return jmlab.ResolvedStream{}, jmlab.NewBusinessError("上游返回了无效的播放地址")
	}
	protocol := "http"
	if strings.Contains(strings.ToLower(streamURL), ".m3u8") {
		protocol = "hls"
	}
	expiresAt := r.now().Add(r.cfg.StreamTTL)
	if upstream, ok := urlExpiry(streamURL, r.now()); ok && upstream.Before(expiresAt) {
		expiresAt = upstream
	}
	return jmlab.ResolvedStream{
		StreamURL:       streamURL,
		Protocol:        protocol,
		RequiredHeaders: olevod.StreamHeaders(),
		ExpiresAt:       expiresAt.UTC().Format(time.RFC3339),
		DirectPlay:      true,
		RequiresProxy:   false,
	}, nil
}

// Probe 解析并轻量探测单个候选。
func (r *Runtime) Probe(ctx context.Context, req jmlab.ProbeRequest) (jmlab.ProbeResponse, error) {
	start := r.now()
	resolved, err := r.Resolve(ctx, jmlab.ResolveRequest{
		CandidateID:      req.CandidateID,
		EncryptedPayload: req.EncryptedPayload,
	})
	if err != nil {
		return jmlab.ProbeResponse{
			Healthy:    false,
			StatusCode: 0,
			DurationMS: r.now().Sub(start).Milliseconds(),
			Error:      "无法解析当前视频流地址",
		}, nil
	}
	healthy, status, errMsg := r.client.ProbeStream(ctx, resolved.StreamURL, resolved.RequiredHeaders)
	return jmlab.ProbeResponse{
		Healthy:    healthy,
		StatusCode: status,
		DurationMS: r.now().Sub(start).Milliseconds(),
		Error:      errMsg,
	}, nil
}

// Action 实现 manifest 里声明的 check / logs 两个只读动作。
func (r *Runtime) Action(ctx context.Context, actionID string, _ jmlab.ActionRequest) (jmlab.ActionResult, error) {
	switch actionID {
	case "check":
		return r.doCheck(ctx), nil
	case "logs":
		if r.journal == nil {
			return jmlab.ActionResult{Message: "暂无日志"}, nil
		}
		return r.journal.Result(), nil
	default:
		return jmlab.ActionResult{}, jmlab.ErrNotFound
	}
}

func (r *Runtime) doCheck(ctx context.Context) jmlab.ActionResult {
	items := []map[string]any{}
	cats, err := r.client.Categories(ctx)
	if err != nil {
		detail := actionError(err)
		items = append(items, map[string]any{"item": "欧乐目录接口", "status": "失败", "detail": detail})
		return jmlab.ActionResult{
			Message: "欧乐连通性检查未通过：" + detail,
			Values:  map[string]any{"status": "失败"},
			Items:   items,
		}
	}
	items = append(items, map[string]any{
		"item":   "欧乐目录接口",
		"status": "正常",
		"detail": fmt.Sprintf("读取 %d 个分类", len(cats)),
	})

	list, err := r.client.Browse(ctx, olevod.Filter{
		Category:   1,
		Area:       "0",
		Year:       "0",
		Type:       0,
		Initial:    "0",
		Membership: 3,
		Sort:       "hot",
	}, 1, 4)
	if err != nil {
		detail := actionError(err)
		items = append(items, map[string]any{"item": "欧乐电影热播列表", "status": "失败", "detail": detail})
		return jmlab.ActionResult{
			Message: "目录接口可访问，但列表检查失败：" + detail,
			Values:  map[string]any{"status": "部分异常"},
			Items:   items,
		}
	}
	items = append(items, map[string]any{
		"item":   "欧乐电影热播列表",
		"status": "正常",
		"detail": fmt.Sprintf("获取 %d 条样本", len(list.Items)),
	})
	if len(list.Items) == 0 {
		return jmlab.ActionResult{
			Message: "目录接口可访问，但热播列表为空，请稍后重试或检查上游站点状态。",
			Values:  map[string]any{"status": "无样本"},
			Items:   items,
		}
	}

	sample := list.Items[0]
	detail, err := r.client.Detail(ctx, int64(sample.ID))
	if err != nil {
		detailText := actionError(err)
		items = append(items, map[string]any{"item": "单样本详情", "status": "失败", "detail": detailText})
		return jmlab.ActionResult{
			Message: "列表可访问，但样本详情检查失败：" + detailText,
			Values:  map[string]any{"status": "部分异常"},
			Items:   items,
		}
	}
	playable := 0
	var firstURL string
	for _, ep := range detail.URLs {
		if u := olevod.NormalizeStreamURL(ep.URL); u != "" {
			playable++
			if firstURL == "" {
				firstURL = u
			}
		}
	}
	items = append(items, map[string]any{
		"item":   "单样本详情",
		"status": "正常",
		"detail": fmt.Sprintf("样本 %d 返回 %d 个公开播放源", int64(detail.ID), playable),
	})
	if firstURL == "" {
		items = append(items, map[string]any{
			"item":   "单样本流探测",
			"status": "未验证",
			"detail": "样本未返回公开播放地址（可能需要 VIP 权益）",
		})
		return jmlab.ActionResult{
			Message: "欧乐接口可访问；样本未返回公开播放地址，需要 VIP 权益的片源未包含在当前模块中。",
			Values:  map[string]any{"status": "部分正常"},
			Items:   items,
		}
	}
	healthy, status, errMsg := r.client.ProbeStream(ctx, firstURL, olevod.StreamHeaders())
	if !healthy {
		items = append(items, map[string]any{"item": "单样本流探测", "status": "失败", "detail": errMsg})
		return jmlab.ActionResult{
			Message: "欧乐接口可访问，但样本播放地址探测失败：" + errMsg,
			Values:  map[string]any{"status": "部分异常"},
			Items:   items,
		}
	}
	items = append(items, map[string]any{
		"item":   "单样本流探测",
		"status": "正常",
		"detail": fmt.Sprintf("播放地址可达（HTTP %d）", status),
	})
	return jmlab.ActionResult{
		Message: "欧乐接口与公开播放源检查通过。",
		Values:  map[string]any{"status": "正常"},
		Items:   items,
	}
}

func (r *Runtime) fetchDetailCached(ctx context.Context, id int64) (*olevod.Detail, error) {
	key := strconv.FormatInt(id, 10)
	return r.detailCache.Do(ctx, key, func(runCtx context.Context) (*olevod.Detail, error) {
		return r.client.Detail(runCtx, id)
	}, func(_ *olevod.Detail, err error) time.Duration {
		if err != nil {
			return 0
		}
		return detailCacheTTL
	})
}

func (r *Runtime) putSummary(s jmlab.MediaSummary) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.summaries) >= 2048 {
		now := r.now()
		for k, v := range r.summaries {
			if !now.Before(v.expires) {
				delete(r.summaries, k)
			}
		}
		if len(r.summaries) >= 2048 {
			r.summaries = map[string]cachedSummary{}
		}
	}
	r.summaries[s.SourceID] = cachedSummary{summary: s, expires: r.now().Add(summaryCacheTTL)}
}

func (r *Runtime) getSummary(id string) (jmlab.MediaSummary, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.summaries[id]
	if !ok || !r.now().Before(e.expires) {
		delete(r.summaries, id)
		return jmlab.MediaSummary{}, false
	}
	return e.summary, true
}

func (r *Runtime) cardToSummary(ctx context.Context, c olevod.Card, rank int) jmlab.MediaSummary {
	id := int64(c.ID)
	if id <= 0 {
		return jmlab.MediaSummary{}
	}
	sid := strconv.FormatInt(id, 10)
	pic := c.PicThumb
	if strings.TrimSpace(pic) == "" {
		pic = c.Pic
	}
	title := strings.TrimSpace(c.Name)
	if title == "" {
		title = "未知影片"
	}
	s := jmlab.MediaSummary{
		SourceID:    sid,
		Title:       title,
		ItemType:    "movie",
		PosterURL:   r.client.Image(ctx, pic),
		SourceURL:   fmt.Sprintf("%s/details-%d-%d.html", olevod.DefaultWebBase, int64(c.TypeID1), id),
		ProviderIDs: map[string]string{siteName: sid},
		Rank:        rank,
	}
	if year := parseYear(string(c.Year)); year > 0 {
		s.ReleaseDate = fmt.Sprintf("%d-01-01", year)
	}
	return s
}

func summaryToFallbackDetail(s jmlab.MediaSummary) jmlab.MediaDetail {
	d := jmlab.MediaDetail{
		SourceID:    s.SourceID,
		ItemType:    "movie",
		Title:       s.Title,
		SourceURL:   s.SourceURL,
		IsAdult:     false,
		ProviderIDs: s.ProviderIDs,
	}
	if s.PosterURL != "" {
		d.Images = []jmlab.Image{{Type: "poster", URL: s.PosterURL, Priority: 1}}
	}
	if len(s.ReleaseDate) >= 4 {
		if y := parseYear(s.ReleaseDate); y > 0 {
			d.ProductionYear = &y
			d.ReleaseDate = fmt.Sprintf("%d-01-01", y)
		}
	}
	return d
}

func (r *Runtime) detailToJMlab(ctx context.Context, d *olevod.Detail) jmlab.MediaDetail {
	id := strconv.FormatInt(int64(d.ID), 10)
	title := strings.TrimSpace(d.Name)
	if title == "" {
		title = "未知影片"
	}
	out := jmlab.MediaDetail{
		SourceID:    id,
		ItemType:    "movie",
		Title:       title,
		Overview:    cleanText(d.Content),
		SourceURL:   fmt.Sprintf("%s/details-%d-%d.html", olevod.DefaultWebBase, int64(d.TypeID1), int64(d.ID)),
		IsAdult:     false,
		ProviderIDs: map[string]string{siteName: id},
	}
	poster := d.PicThumb
	if strings.TrimSpace(poster) == "" {
		poster = d.Pic
	}
	if poster != "" {
		out.Images = []jmlab.Image{{Type: "poster", URL: r.client.Image(ctx, poster), Priority: 1}}
	}
	if year := parseYear(string(d.Year)); year > 0 {
		out.ProductionYear = &year
		out.ReleaseDate = fmt.Sprintf("%d-01-01", year)
	}
	if score := float64(d.Score); score > 0 {
		out.Rating = &score
	}
	seen := map[string]bool{}
	addEntities := func(raw, role string) {
		for _, name := range splitNames(raw) {
			key := role + "\x00" + name
			if seen[key] {
				continue
			}
			seen[key] = true
			out.Entities = append(out.Entities, jmlab.Entity{Name: name, Role: role})
		}
	}
	addEntities(d.Actor, "actor")
	addEntities(d.Director, "director")
	extras := map[string]any{}
	if area := strings.TrimSpace(d.Area); area != "" {
		extras["area"] = area
	}
	if lang := strings.TrimSpace(d.Lang); lang != "" {
		extras["originalLanguage"] = lang
	}
	if remarks := strings.TrimSpace(d.Remarks); remarks != "" {
		extras["remarks"] = remarks
	}
	if int64(d.TypeID1) > 0 {
		extras["olevodCategoryId"] = int64(d.TypeID1)
	}
	if bool(d.Vip) {
		extras["vip"] = true
	}
	if len(extras) > 0 {
		out.ExtraAttributes = extras
	}
	return out
}

func needsVIP(d *olevod.Detail) bool {
	if bool(d.Vip) {
		return true
	}
	for _, ep := range d.URLs {
		if bool(ep.Vip) {
			return true
		}
	}
	return false
}

func urlExpiry(raw string, now time.Time) (time.Time, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return time.Time{}, false
	}
	query := u.Query()
	for _, key := range []string{"expires", "expire", "expires_at"} {
		v := strings.TrimSpace(query.Get(key))
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			continue
		}
		if n > 1e12 {
			n /= 1000
		}
		t := time.Unix(n, 0)
		if t.After(now) {
			return t, true
		}
	}
	return time.Time{}, false
}

func actionError(err error) string {
	mapped := mapError(err)
	if mapped == nil {
		return ""
	}
	return mapped.Error()
}

func mapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return jmlab.NewBusinessError("欧乐接口请求超时，请稍后重试")
	}
	switch {
	case errors.Is(err, olevod.ErrNotFound):
		return jmlab.ErrNotFound
	case errors.Is(err, olevod.ErrBadQuery):
		return jmlab.NewBusinessError("欧乐筛选参数无效")
	case errors.Is(err, olevod.ErrBadResponse):
		return jmlab.NewBusinessError("欧乐返回了无法识别的数据，请稍后重试")
	}
	var apiErr *olevod.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case 12:
			return jmlab.NewBusinessError("当前片源需要登录欧乐账号；本模块仅支持公开片源")
		case 13, 14, 16:
			return jmlab.NewBusinessError("欧乐账号登录状态已失效；本模块仅支持公开片源")
		default:
			return jmlab.NewBusinessError(fmt.Sprintf("欧乐接口请求未完成（网站代码 %d）", apiErr.Code))
		}
	}
	var upErr *olevod.UpstreamError
	if errors.As(err, &upErr) {
		if upErr.Status == 429 {
			return jmlab.NewBusinessError("欧乐接口请求过于频繁，请稍后重试")
		}
		if upErr.Status == 0 {
			return jmlab.NewBusinessError("欧乐服务暂时无法访问，请稍后重试")
		}
		return jmlab.NewBusinessError(fmt.Sprintf("欧乐接口暂时返回异常（HTTP %d），请稍后重试", upErr.Status))
	}
	return jmlab.NewBusinessError("欧乐接口暂时无法访问，请稍后重试")
}
