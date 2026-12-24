package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"javdbjav/internal/cache"
	"javdbjav/internal/code"
	"javdbjav/internal/httpx"
	"javdbjav/internal/sites"
)

const (
	// discoverBudget 是 discover 的整体预算。宿主单次调用上限 2 秒，留出序列化和网络余量。
	discoverBudget = 1800 * time.Millisecond
	// resolveBudget 同理，resolve 也只有 2 秒。
	resolveBudget = 1800 * time.Millisecond

	hitTTL  = 10 * time.Minute // 命中缓存
	missTTL = 2 * time.Minute  // 未命中缓存，避免反复请求被限流

	defaultStreamTTL = 120 * time.Minute
	minStreamTTL     = time.Minute
)

// siteLabel 是 Jellyfin 选源列表里的显示名。
var siteLabel = map[string]string{"jable": "Jable", "missav": "MissAV"}

// candidatePayload 是 encryptedPayload 的内容：只存站点页面地址和番号，不存流地址。
// 宿主在有效期后会用它重新调用 resolve，流地址必须重新取。
type candidatePayload struct {
	Site string `json:"s"`
	Page string `json:"p"`
	Code string `json:"c"`
}

// siteResult 是缓存里的一次探测结果。
type siteResult struct {
	res *sites.Result
	err error
}

// Streams 聚合各站点，对外提供 discover、resolve、probe。
type Streams struct {
	sites    []sites.Site
	cache    *cache.TTL[siteResult]
	streamTT time.Duration
	now      func() time.Time
	jobMu    sync.Mutex
	jobs     map[string]*lookupJob
	queue    []*lookupJob
	workers  int
	journal  *Journal
	runCtx   context.Context
	stop     context.CancelFunc
}

// NewStreams 创建聚合器。streamTTL 为流地址缓存时长，≤0 用默认 120 分钟，最小 1 分钟。
func NewStreams(list []sites.Site, streamTTL time.Duration) *Streams {
	if streamTTL <= 0 {
		streamTTL = defaultStreamTTL
	}
	if streamTTL < minStreamTTL {
		streamTTL = minStreamTTL
	}
	runCtx, stop := context.WithCancel(context.Background())
	return &Streams{sites: list, cache: cache.New[siteResult](2048), streamTT: streamTTL, now: time.Now, jobs: map[string]*lookupJob{}, runCtx: runCtx, stop: stop}
}

func cacheKey(site, normalized string) string { return site + "|" + normalized }

func lookupTTL(r siteResult, _ error) time.Duration {
	switch {
	case r.err == nil:
		return hitTTL
	case errors.Is(r.err, sites.ErrNotFound):
		return missTTL
	case errors.Is(r.err, httpx.ErrBlocked), errors.Is(r.err, sites.ErrParse):
		return missTTL
	default:
		// 取消、超时等瞬时错误不缓存。
		return 0
	}
}

// lookup 查询单个站点，走缓存和请求合并。
func (s *Streams) lookup(ctx context.Context, site sites.Site, normalized string) siteResult {
	key := cacheKey(site.Name(), normalized)
	if v, _, ok := s.cache.Get(key); ok {
		return v
	}
	job := s.enqueue(site, normalized)
	if job == nil {
		return siteResult{err: errPending}
	}
	select {
	case <-job.done:
		return job.result
	case <-ctx.Done():
		return siteResult{err: ctx.Err()}
	}
}

var errPending = errors.New("找源任务正在后台排队或执行")

type lookupJob struct {
	site   sites.Site
	code   string
	page   string
	key    string
	done   chan struct{}
	result siteResult
}

func (s *Streams) enqueue(site sites.Site, normalized string) *lookupJob {
	return s.submit(site, normalized, "")
}
func (s *Streams) submit(site sites.Site, normalized, page string) *lookupJob {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	key := cacheKey(site.Name(), normalized)
	if page != "" {
		key = "refresh|" + site.Name() + "|" + page
	}
	if job := s.jobs[key]; job != nil {
		return job
	}
	if len(s.jobs) >= 512 || s.runCtx.Err() != nil {
		return nil
	}
	// Recheck after taking the queue lock to avoid duplicate work on completion.
	if v, _, ok := s.cache.Get(key); ok && page == "" {
		j := &lookupJob{done: make(chan struct{}), result: v}
		close(j.done)
		return j
	}
	j := &lookupJob{site: site, code: normalized, page: page, key: key, done: make(chan struct{})}
	s.jobs[key] = j
	s.queue = append(s.queue, j)
	if s.workers < 2 {
		s.workers++
		go s.worker()
	}
	return j
}
func (s *Streams) worker() {
	for {
		s.jobMu.Lock()
		if len(s.queue) == 0 {
			s.workers--
			s.jobMu.Unlock()
			return
		}
		j := s.queue[0]
		s.queue = s.queue[1:]
		s.jobMu.Unlock()
		ctx, cancel := context.WithTimeout(s.runCtx, 30*time.Second)
		start := time.Now()
		var res *sites.Result
		var err error
		if j.page != "" {
			res, err = j.site.Refresh(ctx, j.page)
		} else {
			res, err = j.site.Lookup(ctx, j.code)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		cancel()
		v := siteResult{res: res, err: err}
		if j.page == "" || err == nil {
			s.cache.Set(cacheKey(j.site.Name(), j.code), v, nil, lookupTTL(v, nil))
		}
		if s.journal != nil {
			outcome := "found"
			switch {
			case errors.Is(err, sites.ErrNotFound):
				outcome = "not_found"
			case errors.Is(err, httpx.ErrBlocked):
				outcome = "blocked"
			case err != nil:
				outcome = "failed"
			}
			s.journal.Record(httpx.Event{Time: time.Now().UTC().Format(time.RFC3339), Event: "lookup", Site: j.site.Name(), Code: j.code, DurationMS: time.Since(start).Milliseconds(), Outcome: outcome})
		}
		s.jobMu.Lock()
		j.result = v
		delete(s.jobs, j.key)
		close(j.done)
		s.jobMu.Unlock()
	}
}

// Pending also covers rejected submissions so the host retries after queue pressure.
func (s *Streams) Pending(raw string) bool {
	_, pending := s.Snapshot(raw)
	return pending
}

// Snapshot reads each site's candidate and pending state together. A result
// finishing at the caller's deadline cannot disappear between two separate reads.
func (s *Streams) Snapshot(raw string) ([]Candidate, bool) {
	normalized := code.Normalize(raw)
	if normalized == "" {
		return nil, false
	}
	list := []Candidate{}
	pending := false
	for _, site := range s.sites {
		v, _, ok := s.cache.Get(cacheKey(site.Name(), normalized))
		if !ok || errors.Is(v.err, httpx.ErrBlocked) {
			pending = true
		}
		if ok && v.err == nil && v.res != nil && v.res.StreamURL != "" {
			list = append(list, *s.candidateOf(v.res, normalized))
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Chinese && !list[j].Chinese })
	return list, pending
}

// Candidate 是 discover 返回给宿主的一个候选，已确认可解析。
type Candidate struct {
	ID        string
	Label     string
	Quality   string
	Language  string
	Payload   string
	SiteName  string
	Chinese   bool
	StreamURL string
}

// Discover 并行查询各站点，只返回真正取到流地址的站点。
// 超时、被拦、未命中的站点不出现，也不报错。
func (s *Streams) Discover(ctx context.Context, rawCode string) []Candidate {
	normalized := code.Normalize(rawCode)
	if normalized == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, discoverBudget)
	defer cancel()
	s.jobMu.Lock()
	queued := len(s.queue) > 0
	s.jobMu.Unlock()
	if queued {
		for _, site := range s.sites {
			s.enqueue(site, normalized)
		}
		var list []Candidate
		for _, site := range s.sites {
			if r, ok := s.CachedHit(site.Name(), normalized); ok && r.StreamURL != "" {
				list = append(list, *s.candidateOf(r, normalized))
			}
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].Chinese && !list[j].Chinese })
		return list
	}

	out := make([]*Candidate, len(s.sites))
	var wg sync.WaitGroup
	for i, site := range s.sites {
		wg.Add(1)
		go func(i int, site sites.Site) {
			defer wg.Done()
			r := s.lookup(ctx, site, normalized)
			if r.err != nil || r.res == nil || r.res.StreamURL == "" {
				return
			}
			out[i] = s.candidateOf(r.res, normalized)
		}(i, site)
	}
	wg.Wait()

	var list []Candidate
	for _, c := range out {
		if c != nil {
			list = append(list, *c)
		}
	}
	// 中字优先，其次保持站点配置顺序（稳定）。
	sort.SliceStable(list, func(i, j int) bool { return list[i].Chinese && !list[j].Chinese })
	return list
}

func (s *Streams) candidateOf(r *sites.Result, normalized string) *Candidate {
	label := siteLabel[r.Site]
	if label == "" {
		label = r.Site
	}
	language := ""
	if r.ChineseSub {
		label += "（中字）"
		language = "zh"
	}
	payload, _ := json.Marshal(candidatePayload{Site: r.Site, Page: r.PageURL, Code: normalized})
	return &Candidate{
		ID:       r.Site, // 每站只留一个源，站点名即稳定的候选 ID
		Label:    label,
		Language: language,
		Payload:  string(payload),
		SiteName: r.Site,
		Chinese:  r.ChineseSub,
	}
}

// Resolved 是 resolve 的结果。
type Resolved struct {
	StreamURL string
	Headers   map[string]string
	ExpiresAt time.Time
}

// Resolve 取最新流地址。先查缓存；缓存没有时用 payload 里的页面地址重新取流。
func (s *Streams) Resolve(ctx context.Context, candidateID, payload string) (*Resolved, error) {
	var p candidatePayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil || p.Site == "" || p.Page == "" {
		return nil, errors.New("候选引用无效")
	}
	if candidateID != "" && candidateID != p.Site {
		return nil, errors.New("候选引用与站点不匹配")
	}
	site := s.siteByName(p.Site)
	if site == nil {
		return nil, errors.New("站点未启用")
	}
	ctx, cancel := context.WithTimeout(ctx, resolveBudget)
	defer cancel()

	normalized := code.Normalize(p.Code)
	// 缓存命中时直接复用，且页面地址必须一致，防止 payload 被换成别的页面。
	if normalized != "" {
		if v, _, ok := s.cache.Get(cacheKey(p.Site, normalized)); ok && v.err == nil && v.res != nil && v.res.PageURL == p.Page {
			return s.resolvedOf(v.res), nil
		}
	}
	job := s.submit(site, normalized, p.Page)
	if job == nil {
		return nil, errPending
	}
	var res *sites.Result
	var err error
	select {
	case <-job.done:
		res, err = job.result.res, job.result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if normalized != "" {
		s.cache.Set(cacheKey(p.Site, normalized), siteResult{res: res}, nil, hitTTL)
	}
	return s.resolvedOf(res), nil
}

func (s *Streams) resolvedOf(r *sites.Result) *Resolved {
	return &Resolved{StreamURL: r.StreamURL, Headers: r.Headers, ExpiresAt: s.expiryFor(r.StreamURL)}
}

// expiryFor 返回流地址的有效期：默认取配置时长；若流地址参数里带真实过期时间，取较早者。
func (s *Streams) expiryFor(streamURL string) time.Time {
	configured := s.now().Add(s.streamTT)
	if real, ok := expiryFromURL(streamURL, s.now()); ok && real.Before(configured) {
		return real
	}
	return configured
}

// expiryFromURL 从 t=、expires=、e=、exp= 参数解析真实过期时间（Unix 秒）。
// 只接受合理的、未来的时间，其余忽略。
func expiryFromURL(raw string, now time.Time) (time.Time, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return time.Time{}, false
	}
	q := u.Query()
	for _, key := range []string{"expires", "expire", "exp", "e", "t"} {
		v := q.Get(key)
		if v == "" {
			continue
		}
		var sec int64
		for _, r := range v {
			if r < '0' || r > '9' {
				sec = 0
				break
			}
			sec = sec*10 + int64(r-'0')
			// 上限需容纳毫秒时间戳（约 1.7e12），只用来挡住溢出。
			if sec > 1e14 {
				sec = 0
				break
			}
		}
		if sec <= 0 {
			continue
		}
		// 毫秒时间戳折算为秒。
		if sec > 1e11 {
			sec /= 1000
		}
		t := time.Unix(sec, 0)
		if t.After(now.Add(30*time.Second)) && t.Before(now.Add(30*24*time.Hour)) {
			return t, true
		}
	}
	return time.Time{}, false
}

// CachedHit 只读缓存：某站点对该番号是否有未过期的命中结果。不发起上游请求。
func (s *Streams) CachedHit(site, normalized string) (*sites.Result, bool) {
	v, _, ok := s.cache.Get(cacheKey(site, normalized))
	if !ok || v.err != nil || v.res == nil {
		return nil, false
	}
	return v.res, true
}

func (s *Streams) siteByName(name string) sites.Site {
	for _, site := range s.sites {
		if site.Name() == name {
			return site
		}
	}
	return nil
}

// Warm submits to the same bounded queue as Discover; it never creates a second pool.
func (s *Streams) Warm(ctx context.Context, rawCode string, sem chan struct{}) {
	normalized := code.Normalize(rawCode)
	if normalized == "" {
		return
	}
	if ctx.Err() != nil {
		return
	}
	for _, site := range s.sites {
		s.enqueue(site, normalized)
	}
}

// Probe 检查候选是否仍可解析，不读取视频内容。
func (s *Streams) Probe(ctx context.Context, candidateID, payload string) (healthy bool, status int, errText string) {
	ctx, cancel := context.WithTimeout(ctx, resolveBudget)
	defer cancel()
	if _, err := s.Resolve(ctx, candidateID, payload); err != nil {
		return false, 0, safeText(err)
	}
	return true, 200, ""
}

// safeText 把内部错误转成可展示的文本，不泄露 URL 查询串里可能带的令牌。
func safeText(err error) string {
	switch {
	case errors.Is(err, httpx.ErrBlocked):
		return "站点拒绝访问（可能被 Cloudflare 拦截）"
	case errors.Is(err, sites.ErrNotFound):
		return "站点没有这个番号"
	case errors.Is(err, sites.ErrParse):
		return "页面解析失败（可能是站点改版）"
	case errors.Is(err, context.DeadlineExceeded):
		return "请求超时"
	}
	msg := err.Error()
	if i := strings.Index(msg, "?"); i >= 0 {
		msg = msg[:i]
	}
	return msg
}

// errNotFound 返回站点“没有这个番号”的哨兵错误，供连接检查区分“可达但无结果”和“不可达”。
func errNotFound() error { return sites.ErrNotFound }
