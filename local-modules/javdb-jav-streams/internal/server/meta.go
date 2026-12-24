package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"javdbjav/internal/cache"
	"javdbjav/internal/code"
	"javdbjav/internal/javdb"
)

const (
	top250PageSize = 25
	top250Pages    = 10
	// prefetchWorkers 是后台预取详情的并发数。
	prefetchWorkers = 4
	// summaryTTL 是榜单条目在内存里保留多久，供宿主随后逐项调用 detail 时兜底。
	summaryTTL = 30 * time.Minute
	detailTTL  = 30 * time.Minute
)

// Rank 类型和周期，与清单声明一致。
const (
	RankCensored = "censored"
	RankTop250   = "top250"
	PeriodAll    = "all"
)

// Meta 实现信息接口。它只持有一份不可变的 API 客户端，配置变化时由调用方重建。
type Meta struct {
	api     API
	streams *Streams
	now     func() time.Time

	// detailFlight 缓存详情并合并同一个 ID 的并发请求。
	detailFlight *cache.TTL[javdb.Detail]

	mu        sync.Mutex
	summaries map[string]cachedSummary // sourceId → 榜单条目，用于详情失败时兜底
	prefix    string
	prefixAt  time.Time
	prefixErr bool
	sem       chan struct{}
}

type cachedSummary struct {
	s       javdb.Summary
	expires time.Time
}

// API 是 JavDB 客户端的最小接口，便于测试替换。
type API interface {
	Rankings(ctx context.Context, period string) ([]javdb.Movie, error)
	Top250(ctx context.Context, page, limit int) ([]javdb.Movie, error)
	Detail(ctx context.Context, id string) (javdb.Movie, error)
	Search(ctx context.Context, query string, page, limit int) ([]javdb.Movie, error)
	Startup(ctx context.Context) (map[string]jsonRaw, error)
}

// NewMeta 创建信息服务。streams 可为 nil（只预取详情，不预热视频）。
func NewMeta(api API, streams *Streams) *Meta {
	return &Meta{
		api: api, streams: streams, now: time.Now,
		summaries:    map[string]cachedSummary{},
		detailFlight: cache.New[javdb.Detail](4096),
		sem:          make(chan struct{}, prefetchWorkers),
	}
}

// imagePrefix 读取 /startup 的 web_image_prefix，结果缓存 6 小时；失败 5 分钟内不重试。
func (m *Meta) imagePrefix(ctx context.Context) string {
	m.mu.Lock()
	if !m.prefixAt.IsZero() {
		ttl := 6 * time.Hour
		if m.prefixErr {
			ttl = 5 * time.Minute
		}
		if m.now().Before(m.prefixAt.Add(ttl)) {
			p := m.prefix
			m.mu.Unlock()
			return p
		}
	}
	m.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	data, err := m.api.Startup(cctx)
	prefix := ""
	if err == nil {
		prefix = rawStr(data["web_image_prefix"])
	}
	m.mu.Lock()
	m.prefix, m.prefixAt, m.prefixErr = prefix, m.now(), prefix == ""
	m.mu.Unlock()
	return prefix
}

// Summary 是返回给宿主的榜单条目。
type Summary = javdb.Summary

// Ranking 读取一个榜单。登录失效时返回 javdb.ErrAuthRequired，宿主会保留旧快照。
func (m *Meta) Ranking(ctx context.Context, rankingType, period string, page int) ([]Summary, error) {
	if page < 1 {
		page = 1
	}
	var movies []javdb.Movie
	var err error
	switch rankingType {
	case RankCensored:
		if period != "daily" && period != "weekly" && period != "monthly" {
			return nil, errors.New("不支持的榜单周期")
		}
		// 日、周、月榜没有分页，只有第 1 页有内容；其余页返回空，宿主据此停止。
		if page > 1 {
			return nil, nil
		}
		movies, err = m.api.Rankings(ctx, period)
	case RankTop250:
		if period != PeriodAll {
			return nil, errors.New("不支持的榜单周期")
		}
		if page > top250Pages {
			return nil, nil
		}
		movies, err = m.api.Top250(ctx, page, top250PageSize)
	default:
		return nil, errors.New("不支持的榜单类型")
	}
	if err != nil {
		return nil, err
	}
	prefix := m.imagePrefix(ctx)
	out := make([]Summary, 0, len(movies))
	seen := map[string]bool{}
	offset := 0
	if rankingType == RankTop250 {
		offset = (page - 1) * top250PageSize
	}
	for i, movie := range movies {
		rank := offset + i + 1
		if rank > 250 {
			break
		}
		s, ok := javdb.SummaryOf(movie, rank, prefix)
		if !ok || seen[s.SourceID] {
			continue
		}
		seen[s.SourceID] = true
		out = append(out, s)
		m.remember(s)
	}
	// Top250 的详情逐项串行调用会很慢；返回榜单的同时在后台并发预取。
	if rankingType == RankTop250 || len(out) > 0 {
		m.prefetch(out)
	}
	return out, nil
}

func (m *Meta) remember(s Summary) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.summaries) > 4096 {
		m.summaries = map[string]cachedSummary{}
	}
	m.summaries[s.SourceID] = cachedSummary{s: s, expires: m.now().Add(summaryTTL)}
}

func (m *Meta) summaryOf(id string) *Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.summaries[id]; ok && m.now().Before(c.expires) {
		s := c.s
		return &s
	}
	return nil
}

// prefetch 后台并发预取详情，并预热两站视频结果。不阻塞榜单返回，失败只是不缓存。
func (m *Meta) prefetch(list []Summary) {
	if len(list) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		jobs := make(chan Summary)
		var wg sync.WaitGroup
		for i := 0; i < prefetchWorkers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for s := range jobs {
					if ctx.Err() != nil {
						return
					}
					dctx, dcancel := context.WithTimeout(ctx, 8*time.Second)
					_, _ = m.fetchDetail(dctx, s.SourceID)
					dcancel()
					if m.streams != nil && s.Code != "" {
						m.streams.Warm(ctx, s.Code, m.sem)
					}
				}
			}()
		}
		for _, s := range list {
			select {
			case jobs <- s:
			case <-ctx.Done():
			}
		}
		close(jobs)
		wg.Wait()
	}()
}

// fetchDetail 取详情，成功时缓存。同一个 ID 的并发请求合并成一次：
// 宿主串行取详情时，后台预取可能仍在途中，合并后会复用它而不是重复请求上游。
func (m *Meta) fetchDetail(ctx context.Context, id string) (javdb.Detail, error) {
	return m.detailFlight.Do(ctx, id, func(c context.Context) (javdb.Detail, error) {
		movie, err := m.api.Detail(c, id)
		if err != nil {
			return javdb.Detail{}, err
		}
		d, ok := javdb.DetailOf(movie, m.summaryOf(id), m.imagePrefix(c), "")
		if !ok {
			return javdb.Detail{}, errors.New("详情内容无效")
		}
		return d, nil
	}, func(_ javdb.Detail, err error) time.Duration {
		if err != nil {
			return 0 // 失败不缓存，下次重试
		}
		return detailTTL
	})
}

// Detail 返回详情。详情接口失败（包括登录失效以外的任何错误）时，若榜单列表里有该条目，
// 用列表字段兜底，保证宿主的榜单任务不会因单项失败而整体失败。
// 没有任何可用信息时才返回错误。
func (m *Meta) Detail(ctx context.Context, id string) (javdb.Detail, error) {
	d, err := m.fetchDetail(ctx, id)
	if err == nil {
		m.addMissAVCover(ctx, &d)
		return d, nil
	}
	if ctx.Err() != nil {
		return javdb.Detail{}, ctx.Err()
	}
	if s := m.summaryOf(id); s != nil {
		fallback, ok := javdb.DetailOf(javdb.Movie{"id": id}, s, m.imagePrefix(ctx), "")
		if ok {
			fallback.Title = s.Title
			if s.PosterURL != "" && len(fallback.Covers) == 0 {
				fallback.Covers = []string{s.PosterURL}
			}
			return fallback, nil
		}
	}
	return javdb.Detail{}, err
}

// addMissAVCover 在两站已有 MissAV 命中缓存时，把它的封面加到最后作为兜底。
// 只读缓存，不为封面发起新的上游请求。
func (m *Meta) addMissAVCover(_ context.Context, d *javdb.Detail) {
	if m.streams == nil || d.Code == "" {
		return
	}
	if _, ok := m.streams.CachedHit("missav", code.Normalize(d.Code)); !ok {
		return
	}
	extra := javdb.MissAVCoverURL(code.Normalize(d.Code))
	if extra == "" {
		return
	}
	for _, c := range d.Covers {
		if c == extra {
			return
		}
	}
	d.Covers = append(d.Covers, extra)
}

// Search 按关键词搜索，返回条目和总数的估计值。
func (m *Meta) Search(ctx context.Context, query string, page, pageSize int) ([]Summary, int, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []Summary{}, 0, nil
	}
	movies, err := m.api.Search(ctx, query, page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	prefix := m.imagePrefix(ctx)
	out := make([]Summary, 0, len(movies))
	seen := map[string]bool{}
	for _, movie := range movies {
		s, ok := javdb.SummaryOf(movie, 0, prefix)
		if !ok || seen[s.SourceID] {
			continue
		}
		seen[s.SourceID] = true
		out = append(out, s)
		m.remember(s)
	}
	total := (page-1)*pageSize + len(out)
	if len(out) == pageSize {
		total++ // 满页时提示还有下一页
	}
	return out, total, nil
}

// jsonRaw 是 /startup 返回的原始字段。
type jsonRaw = json.RawMessage

// rawStr 把原始 JSON 字段读成字符串，不是字符串时返回空串。
func rawStr(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}
