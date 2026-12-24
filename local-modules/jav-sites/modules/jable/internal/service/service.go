// Package service 实现 jav-jable 的 JMlab 复合模块协议适配。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"javsites/modules/jable/internal/jable"
	"javsites/pkg/cache"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
	"javsites/pkg/mirrors"
)

const (
	siteName          = "jable"
	defaultStreamTTL  = 120 * time.Minute
	minStreamTTL      = time.Minute
	maxStreamTTL      = 24 * time.Hour
	summaryCacheTTL   = 30 * time.Minute
	detailCacheTTL    = 30 * time.Minute
	streamHitTTL      = 10 * time.Minute
	streamMissTTL     = 2 * time.Minute
	discoverWaitLimit = 1800 * time.Millisecond
	resolveWaitLimit  = 1800 * time.Millisecond
	retryAfterMS      = 3000
	maxRankingItems   = 250
	maxRankingPages   = 2
)

// Config 是单次请求的不可变 Jable 模块配置。
type Config struct {
	Mirrors   []string
	Proxy     string
	StreamTTL time.Duration
}

// ParseConfig 从 X-JMlab-Module-Config 解码业务配置。
func ParseConfig(raw map[string]any) Config {
	cfg := Config{
		Mirrors:   mirrors.ParseList(jmlab.ConfigStr(raw, "jableMirror")),
		Proxy:     jmlab.ConfigStr(raw, "upstreamProxy"),
		StreamTTL: defaultStreamTTL,
	}
	if len(cfg.Mirrors) == 0 {
		cfg.Mirrors = append([]string(nil), jable.DefaultMirrors...)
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

// Fingerprint 返回配置指纹（用于 Runtime 缓存隔离）。
func (c Config) Fingerprint() string {
	return strings.Join(c.Mirrors, ",") + "\x00" + c.Proxy + "\x00" + c.StreamTTL.String()
}

type streamPayload struct {
	Site string `json:"s"`
	Slug string `json:"slug"`
}

type cachedStream struct {
	best jable.BestStream
	err  error
}

type cachedSummary struct {
	summary jmlab.MediaSummary
	expires time.Time
}

// Runtime 实现 jmlab.Runtime。
type Runtime struct {
	cfg       Config
	client    *jable.Client
	journal   *jmlab.Journal
	now       func() time.Time

	detailCache *cache.TTL[jable.DetailResult]
	streamCache *cache.TTL[cachedStream]
	queue       *jmlab.JobQueue[cachedStream]

	mu         sync.Mutex
	summaries  map[string]cachedSummary
	pageCounts map[string]int // rankingType|period -> 第1页条数，用于第2页顺延 rank
	prefetchCh chan string
	closeOnce  sync.Once
	stopCtx    context.Context
	stopCancel context.CancelFunc
}

// Factory 是给 jmlab.NewServer 使用的 RuntimeFactory。
func Factory(raw map[string]any, governor *httpx.Governor, journal *jmlab.Journal) (string, jmlab.Runtime, error) {
	cfg := ParseConfig(raw)
	hc, err := httpx.New(httpx.Options{
		Proxy:   cfg.Proxy,
		Timeout: 10 * time.Second,
		Browser: true,
	})
	if err != nil {
		return "", nil, err
	}
	mSet := mirrors.New(cfg.Mirrors, jable.DefaultMirrors)
	var wrapped httpx.Client = hc
	if governor != nil {
		wrapped = governor.Wrap(siteName, hc)
	}
	rt := NewRuntime(cfg, jable.NewClient(wrapped, mSet), journal)
	return cfg.Fingerprint(), rt, nil
}

// NewRuntime 创建绑定到指定 Client 的 Jable Runtime（也便于离线测试注入假站点客户端）。
func NewRuntime(cfg Config, client *jable.Client, journal *jmlab.Journal) *Runtime {
	if cfg.StreamTTL <= 0 {
		cfg.StreamTTL = defaultStreamTTL
	}
	stopCtx, stopCancel := context.WithCancel(context.Background())
	rt := &Runtime{
		cfg:         cfg,
		client:      client,
		journal:     journal,
		now:         time.Now,
		detailCache: cache.New[jable.DetailResult](2048),
		streamCache: cache.New[cachedStream](2048),
		queue:       jmlab.NewJobQueue[cachedStream](512, 2, 30*time.Second),
		summaries:   map[string]cachedSummary{},
		pageCounts:  map[string]int{},
		prefetchCh:  make(chan string, 128),
		stopCtx:     stopCtx,
		stopCancel:  stopCancel,
	}
	go rt.prefetchLoop()
	return rt
}

// Close 停止后台预取与有界找源队列。
func (r *Runtime) Close() {
	r.closeOnce.Do(func() {
		r.stopCancel()
		r.queue.Close()
	})
}

func (r *Runtime) Capabilities() jmlab.Capabilities {
	return jmlab.Capabilities{
		SupportedTypes:        []string{"movie"},
		SupportsSearch:        true,
		SupportsRankings:      true,
		SupportsStreams:       true,
		AvailableRankingTypes: jable.RankingIDs(),
	}
}

func (r *Runtime) Search(ctx context.Context, req jmlab.SearchRequest) (jmlab.SearchResponse, error) {
	if req.ItemType != "" && req.ItemType != "movie" {
		return jmlab.SearchResponse{Items: []jmlab.MediaSummary{}, Total: 0}, nil
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	res, err := r.client.Search(ctx, req.Query, page)
	if err != nil {
		return jmlab.SearchResponse{}, mapError(err)
	}
	items := make([]jmlab.MediaSummary, 0, len(res.Items))
	for _, card := range res.Items {
		s := cardToSummary(card, 0)
		r.putSummary(s)
		items = append(items, s)
	}
	total := len(items)
	if res.TotalPages > page && len(items) > 0 {
		total = len(items) * res.TotalPages
	}
	return jmlab.SearchResponse{Items: items, Total: total}, nil
}

func (r *Runtime) Rankings(ctx context.Context, req jmlab.RankingsRequest) (jmlab.RankingsResponse, error) {
	cat, ok := jable.CategoryByID(req.RankingType)
	if !ok {
		return jmlab.RankingsResponse{}, jmlab.NewBusinessError("不支持的 Jable 榜单类型")
	}
	period := req.Period
	if period == "" {
		period = "all"
	}
	if period != "all" {
		return jmlab.RankingsResponse{}, jmlab.NewBusinessError("不支持的 Jable 榜单周期")
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	if page > maxRankingPages {
		return jmlab.RankingsResponse{
			RankingType: cat.ID,
			Period:      period,
			ObservedAt:  r.now().UTC().Format(time.RFC3339),
			Items:       []jmlab.MediaSummary{},
		}, nil
	}
	res, err := r.client.FetchListing(ctx, cat.Path, page)
	if err != nil {
		return jmlab.RankingsResponse{}, mapError(err)
	}

	key := cat.ID + "|" + period
	offset := 0
	r.mu.Lock()
	if page == 1 {
		r.pageCounts[key] = len(res.Items)
	} else {
		offset = r.pageCounts[key]
		if offset == 0 {
			offset = (page - 1) * max(len(res.Items), 12)
		}
	}
	r.mu.Unlock()

	items := make([]jmlab.MediaSummary, 0, len(res.Items))
	for i, card := range res.Items {
		rank := offset + i + 1
		if rank > maxRankingItems {
			break
		}
		s := cardToSummary(card, rank)
		r.putSummary(s)
		items = append(items, s)
		r.schedulePrefetch(card.Slug)
	}
	return jmlab.RankingsResponse{
		RankingType: cat.ID,
		Period:      period,
		ObservedAt:  r.now().UTC().Format(time.RFC3339),
		Items:       items,
	}, nil
}

func (r *Runtime) Detail(ctx context.Context, req jmlab.DetailRequest) (jmlab.MediaDetail, error) {
	slug, ok := jable.ValidSlug(req.SourceID)
	if !ok {
		return jmlab.MediaDetail{}, jmlab.ErrNotFound
	}
	detail, err := r.fetchDetailCached(ctx, slug)
	if err != nil {
		// 详情失败时用榜单/搜索摘要兜底，保证宿主 5 分钟榜单任务不因单条抖动整榜失败
		if fallback, ok := r.getSummary(slug); ok {
			return summaryToFallbackDetail(fallback), nil
		}
		return jmlab.MediaDetail{}, mapError(err)
	}
	return r.detailToJMlab(detail), nil
}

// Discover 仅解析本模块自己入库的作品（providerIds.jable），不对其他模块作品做跨站搜索。
func (r *Runtime) Discover(ctx context.Context, req jmlab.DiscoverRequest) (jmlab.DiscoverResponse, error) {
	rawSlug := strings.TrimSpace(req.ProviderIDs["jable"])
	if rawSlug == "" {
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
	}
	slug, ok := jable.ValidSlug(rawSlug)
	if !ok {
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
	}

	// 1. 优先命中流缓存
	if cached, _, hit := r.streamCache.Get(slug); hit {
		if cached.err != nil {
			return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
		}
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{buildCandidate(cached.best)}}, nil
	}

	// 2. 进入有界后台队列，在 1.8 秒内等待；超时返回 pending 交由宿主异步补齐
	waitCtx, cancel := context.WithTimeout(ctx, discoverWaitLimit)
	defer cancel()
	res, _, completed, pending := r.queue.Submit(waitCtx, slug, func(jobCtx context.Context) (cachedStream, error) {
		cs := r.resolveAndCache(jobCtx, slug)
		return cs, nil
	})
	if !completed {
		return jmlab.DiscoverResponse{
			Candidates:   []jmlab.StreamCandidate{},
			Pending:      pending,
			RetryAfterMS: retryAfterMS,
		}, nil
	}
	if res.err != nil {
		return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{}}, nil
	}
	return jmlab.DiscoverResponse{Candidates: []jmlab.StreamCandidate{buildCandidate(res.best)}}, nil
}

func (r *Runtime) Resolve(ctx context.Context, req jmlab.ResolveRequest) (jmlab.ResolvedStream, error) {
	var p streamPayload
	if err := json.Unmarshal([]byte(req.EncryptedPayload), &p); err != nil || p.Site != siteName {
		return jmlab.ResolvedStream{}, jmlab.NewBusinessError("无效的播放载荷")
	}
	slug, ok := jable.ValidSlug(p.Slug)
	if !ok {
		return jmlab.ResolvedStream{}, jmlab.ErrNotFound
	}

	var best jable.BestStream
	if cached, _, hit := r.streamCache.Get(slug); hit && cached.err == nil && !isExpired(cached.best, r.now()) {
		best = cached.best
	} else {
		resolveCtx, cancel := context.WithTimeout(ctx, resolveWaitLimit)
		defer cancel()
		cs, _, completed, _ := r.queue.Submit(resolveCtx, slug, func(jobCtx context.Context) (cachedStream, error) {
			return r.resolveAndCache(jobCtx, slug), nil
		})
		if !completed {
			return jmlab.ResolvedStream{}, context.DeadlineExceeded
		}
		if cs.err != nil {
			return jmlab.ResolvedStream{}, mapError(cs.err)
		}
		best = cs.best
	}

	expiresAt := r.now().UTC().Add(r.cfg.StreamTTL)
	return jmlab.ResolvedStream{
		StreamURL:       best.StreamURL,
		Protocol:        "hls",
		RequiredHeaders: best.Headers,
		ExpiresAt:       expiresAt.UTC().Format(time.RFC3339),
		DirectPlay:      true,
		RequiresProxy:   false,
	}, nil
}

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

func (r *Runtime) Action(ctx context.Context, actionID string, _ jmlab.ActionRequest) (jmlab.ActionResult, error) {
	if actionID != "check" {
		return jmlab.ActionResult{}, jmlab.ErrNotFound
	}
	return r.doCheck(ctx), nil
}

func (r *Runtime) doCheck(ctx context.Context) jmlab.ActionResult {
	items := []map[string]any{}
	listRes, err := r.client.FetchListing(ctx, "/hot/", 1)
	if err != nil {
		statusText := "失败"
		detailText := "无法连接 Jable，请检查网络或配置上游代理"
		if errors.Is(err, httpx.ErrBlocked) {
			statusText = "受阻/冷却"
			detailText = "当前镜像返回访问限制或处于冷却期，请检查镜像顺序、更换代理或稍后再试"
		}
		items = append(items, map[string]any{
			"item":   "Jable 列表连通性",
			"status": statusText,
			"detail": detailText,
		})
		return jmlab.ActionResult{
			Message: "Jable 连通性检查未通过：" + detailText,
			Values:  map[string]any{"status": statusText},
			Items:   items,
		}
	}
	items = append(items, map[string]any{
		"item":   "Jable 列表连通性",
		"status": "正常",
		"detail": fmt.Sprintf("镜像 %s 可访问，获取 %d 条条目", listRes.Host, len(listRes.Items)),
	})
	if len(listRes.Items) == 0 {
		return jmlab.ActionResult{
			Message: "镜像可连通，但未解析出列表条目，站点页面结构可能已变化。",
			Values:  map[string]any{"status": "解析异常"},
			Items:   items,
		}
	}

	sample := listRes.Items[0]
	detail, err := r.fetchDetailCached(ctx, sample.Slug)
	if err != nil {
		items = append(items, map[string]any{
			"item":   "单样本详情与流解析",
			"status": "失败",
			"detail": fmt.Sprintf("样本 %s 详情抓取失败", sample.Slug),
		})
		return jmlab.ActionResult{
			Message: "列表可访问，但样本详情页解析失败。",
			Values:  map[string]any{"status": "部分异常"},
			Items:   items,
		}
	}
	best, err := r.client.ResolveBestStream(ctx, detail)
	if err != nil {
		items = append(items, map[string]any{
			"item":   "单样本流解析",
			"status": "失败",
			"detail": fmt.Sprintf("样本 %s 未提取到可用 HLS 流地址", sample.Slug),
		})
		return jmlab.ActionResult{
			Message: "列表与详情可访问，但未提取到视频流。",
			Values:  map[string]any{"status": "流解析失败"},
			Items:   items,
		}
	}
	r.cacheBestStream(sample.Slug, best, nil)
	items = append(items, map[string]any{
		"item":   "单样本流解析",
		"status": "正常",
		"detail": fmt.Sprintf("样本 %s 解析成功（直连 HLS）", sample.Slug),
	})
	return jmlab.ActionResult{
		Message: fmt.Sprintf("连接正常（镜像：%s），单样本详情与流解析通过。", listRes.Host),
		Values:  map[string]any{"status": "正常"},
		Items:   items,
	}
}

func (r *Runtime) fetchDetailCached(ctx context.Context, slug string) (jable.DetailResult, error) {
	detail, err := r.detailCache.Do(ctx, slug, func(runCtx context.Context) (jable.DetailResult, error) {
		d, err := r.client.FetchDetail(runCtx, slug)
		if err != nil {
			return jable.DetailResult{}, err
		}
		// 拿到详情页时直接预解流地址并写入流缓存，避免入库后 discover 二次抓页面
		if best, serr := r.client.ResolveBestStream(runCtx, d); serr == nil {
			r.cacheBestStream(slug, best, nil)
		}
		return d, nil
	}, func(_ jable.DetailResult, err error) time.Duration {
		if err == nil {
			return detailCacheTTL
		}
		return 0
	})
	return detail, err
}

func (r *Runtime) resolveAndCache(ctx context.Context, slug string) cachedStream {
	if existing, _, ok := r.streamCache.Get(slug); ok {
		return existing
	}
	detail, err := r.fetchDetailCached(ctx, slug)
	if err != nil {
		cs := cachedStream{err: err}
		r.cacheBestStream(slug, jable.BestStream{}, err)
		return cs
	}
	if existing, _, ok := r.streamCache.Get(slug); ok && existing.err == nil {
		return existing
	}
	best, err := r.client.ResolveBestStream(ctx, detail)
	cs := cachedStream{best: best, err: err}
	r.cacheBestStream(slug, best, err)
	return cs
}

func (r *Runtime) cacheBestStream(slug string, best jable.BestStream, err error) {
	ttl := streamTTLFor(err)
	if ttl > 0 {
		r.streamCache.Set(slug, cachedStream{best: best, err: err}, nil, ttl)
	}
}

func streamTTLFor(err error) time.Duration {
	switch {
	case err == nil:
		return streamHitTTL
	case errors.Is(err, jable.ErrNotFound), errors.Is(err, jable.ErrNoStream), errors.Is(err, jable.ErrParse), errors.Is(err, httpx.ErrBlocked):
		return streamMissTTL
	default:
		return 0
	}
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

func (r *Runtime) getSummary(slug string) (jmlab.MediaSummary, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.summaries[slug]
	if !ok || !r.now().Before(e.expires) {
		delete(r.summaries, slug)
		return jmlab.MediaSummary{}, false
	}
	return e.summary, true
}

func (r *Runtime) schedulePrefetch(slug string) {
	select {
	case r.prefetchCh <- slug:
	default:
	}
}

func (r *Runtime) prefetchLoop() {
	for {
		select {
		case <-r.stopCtx.Done():
			return
		case slug := <-r.prefetchCh:
			if _, _, ok := r.detailCache.Get(slug); ok {
				continue
			}
			ctx, cancel := context.WithTimeout(r.stopCtx, 12*time.Second)
			_, _ = r.fetchDetailCached(ctx, slug)
			cancel()
		}
	}
}

func cardToSummary(c jable.Card, rank int) jmlab.MediaSummary {
	pids := map[string]string{"jable": c.Slug}
	if c.WorkCode != "" {
		pids["code"] = c.WorkCode
	}
	return jmlab.MediaSummary{
		SourceID:    c.Slug,
		Title:       c.Title,
		ItemType:    "movie",
		PosterURL:   c.CoverURL,
		SourceURL:   c.SourceURL,
		ProviderIDs: pids,
		Rank:        rank,
	}
}

func summaryToFallbackDetail(s jmlab.MediaSummary) jmlab.MediaDetail {
	d := jmlab.MediaDetail{
		SourceID:    s.SourceID,
		ItemType:    "movie",
		Title:       s.Title,
		SourceURL:   s.SourceURL,
		IsAdult:     true,
		ProviderIDs: s.ProviderIDs,
	}
	if s.PosterURL != "" {
		d.Images = []jmlab.Image{{Type: "poster", URL: s.PosterURL, Priority: 1}}
	}
	return d
}

func (r *Runtime) detailToJMlab(d jable.DetailResult) jmlab.MediaDetail {
	pids := map[string]string{"jable": d.Slug}
	if d.WorkCode != "" {
		pids["code"] = d.WorkCode
	}
	out := jmlab.MediaDetail{
		SourceID:    d.Slug,
		ItemType:    "movie",
		Title:       d.Title,
		Overview:    d.Overview,
		SourceURL:   d.SourceURL,
		IsAdult:     true,
		ProviderIDs: pids,
	}
	if d.CoverURL != "" {
		out.Images = []jmlab.Image{{Type: "poster", URL: d.CoverURL, Priority: 1}}
	}
	for _, ent := range d.Entities {
		out.Entities = append(out.Entities, jmlab.Entity{
			Name:      ent.Name,
			Role:      ent.Role,
			SourceID:  ent.SourceID,
			AvatarURL: ent.AvatarURL,
		})
	}
	edList := []string{}
	if d.Editions.ChineseSub {
		edList = append(edList, "中文字幕")
	}
	if d.Editions.Uncensored {
		edList = append(edList, "无码")
	}
	if len(edList) > 0 || d.WorkCode != "" {
		out.ExtraAttributes = map[string]any{}
		if d.WorkCode != "" {
			out.ExtraAttributes["code"] = d.WorkCode
		}
		if len(edList) > 0 {
			out.ExtraAttributes["editions"] = edList
		}
	}
	return out
}

func buildCandidate(best jable.BestStream) jmlab.StreamCandidate {
	label := "Jable 直连"
	var lang string
	if best.Editions.ChineseSub {
		label += " · 中字"
		lang = "zh"
	}
	if best.Editions.Uncensored {
		label += " · 无码"
	}
	rawPayload, _ := json.Marshal(streamPayload{Site: siteName, Slug: best.Slug})
	return jmlab.StreamCandidate{
		CandidateID:      "jable:" + best.Slug + ":best",
		Label:            label,
		Protocol:         "hls",
		Language:         lang,
		IsPreview:        false,
		EncryptedPayload: string(rawPayload),
	}
}

func isExpired(_ jable.BestStream, _ time.Time) bool {
	// 流地址有效期由 streamCache 的 TTL 控制，不单独判断上游过期。
	return false
}

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, jable.ErrNotFound):
		return jmlab.ErrNotFound
	case errors.Is(err, jable.ErrNoStream):
		return jmlab.NewBusinessError("此影片未找到可用的 HLS 播放源")
	case errors.Is(err, httpx.ErrBlocked):
		return httpx.ErrBlocked
	case errors.Is(err, jable.ErrParse):
		return jmlab.NewBusinessError("Jable 页面结构未能识别，请通过检查连接查看诊断")
	default:
		return err
	}
}
