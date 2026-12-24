package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"javdbjav/internal/cache"
	"javdbjav/internal/javdb"
	"javdbjav/internal/sites"
)

// fakeAPI 是可编程的假 JavDB。
type fakeAPI struct {
	mu          sync.Mutex
	rankings    func(period string) ([]javdb.Movie, error)
	top250      func(page, limit int) ([]javdb.Movie, error)
	detail      func(id string) (javdb.Movie, error)
	search      func(q string) ([]javdb.Movie, error)
	startup     func() (map[string]jsonRaw, error)
	detailCalls atomic.Int32
	startupCall atomic.Int32
	inflight    atomic.Int32
	peak        atomic.Int32
}

func (f *fakeAPI) Rankings(_ context.Context, period string) ([]javdb.Movie, error) {
	return f.rankings(period)
}
func (f *fakeAPI) Top250(_ context.Context, page, limit int) ([]javdb.Movie, error) {
	return f.top250(page, limit)
}
func (f *fakeAPI) Detail(_ context.Context, id string) (javdb.Movie, error) {
	f.detailCalls.Add(1)
	n := f.inflight.Add(1)
	defer f.inflight.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	return f.detail(id)
}
func (f *fakeAPI) Search(_ context.Context, q string, _, _ int) ([]javdb.Movie, error) {
	return f.search(q)
}
func (f *fakeAPI) Startup(context.Context) (map[string]jsonRaw, error) {
	f.startupCall.Add(1)
	if f.startup == nil {
		return map[string]jsonRaw{}, nil
	}
	return f.startup()
}

func movies(n int, start int) []javdb.Movie {
	out := make([]javdb.Movie, n)
	for i := range out {
		id := start + i
		out[i] = javdb.Movie{"id": fmt.Sprintf("ID%04d", id), "number": fmt.Sprintf("ABC-%03d", id), "title": fmt.Sprintf("作品%d", id)}
	}
	return out
}

func okDetail(id string) (javdb.Movie, error) {
	n, _ := strconv.Atoi(id[2:])
	return javdb.Movie{"id": id, "number": fmt.Sprintf("ABC-%03d", n), "title": "详情标题", "release_date": "2024-01-02"}, nil
}

func TestCensoredRankingFirstPage(t *testing.T) {
	api := &fakeAPI{rankings: func(period string) ([]javdb.Movie, error) {
		if period != "weekly" {
			t.Errorf("period = %s", period)
		}
		return movies(60, 1), nil
	}, detail: okDetail}
	m := NewMeta(api, nil)
	got, err := m.Ranking(context.Background(), RankCensored, "weekly", 1)
	if err != nil || len(got) != 60 {
		t.Fatalf("len=%d err=%v", len(got), err)
	}
	for i, s := range got {
		if s.Rank != i+1 || s.SourceID == "" || s.Code == "" {
			t.Fatalf("got[%d] = %+v", i, s)
		}
	}
}

func TestCensoredRankingHasNoSecondPage(t *testing.T) {
	var calls atomic.Int32
	api := &fakeAPI{rankings: func(string) ([]javdb.Movie, error) { calls.Add(1); return movies(60, 1), nil }, detail: okDetail}
	m := NewMeta(api, nil)
	got, err := m.Ranking(context.Background(), RankCensored, "daily", 2)
	if err != nil || len(got) != 0 {
		t.Fatalf("第 2 页应为空: %v %v", got, err)
	}
	if calls.Load() != 0 {
		t.Error("第 2 页不应请求上游")
	}
}

func TestRankingRejectsUnknownTypeAndPeriod(t *testing.T) {
	m := NewMeta(&fakeAPI{}, nil)
	for _, c := range [][2]string{{"nope", "daily"}, {RankCensored, "yearly"}, {RankTop250, "daily"}, {RankCensored, PeriodAll}} {
		if _, err := m.Ranking(context.Background(), c[0], c[1], 1); err == nil {
			t.Errorf("%v 应被拒绝", c)
		}
	}
}

func TestTop250PaginationAndRankOffsets(t *testing.T) {
	var pages []int
	var mu sync.Mutex
	api := &fakeAPI{top250: func(page, limit int) ([]javdb.Movie, error) {
		mu.Lock()
		pages = append(pages, page)
		mu.Unlock()
		if limit != 25 {
			t.Errorf("limit = %d", limit)
		}
		return movies(25, (page-1)*25+1), nil
	}, detail: okDetail}
	m := NewMeta(api, nil)
	p1, err := m.Ranking(context.Background(), RankTop250, PeriodAll, 1)
	if err != nil || len(p1) != 25 || p1[0].Rank != 1 || p1[24].Rank != 25 {
		t.Fatalf("第 1 页: len=%d err=%v", len(p1), err)
	}
	p3, _ := m.Ranking(context.Background(), RankTop250, PeriodAll, 3)
	if len(p3) != 25 || p3[0].Rank != 51 || p3[24].Rank != 75 {
		t.Fatalf("第 3 页 rank 应从 51 开始: %+v", p3[0])
	}
	p10, _ := m.Ranking(context.Background(), RankTop250, PeriodAll, 10)
	if len(p10) != 25 || p10[24].Rank != 250 {
		t.Fatalf("第 10 页应止于 250: %+v", p10[len(p10)-1])
	}
	p11, err := m.Ranking(context.Background(), RankTop250, PeriodAll, 11)
	if err != nil || len(p11) != 0 {
		t.Fatalf("第 11 页应为空: %v %v", p11, err)
	}
}

func TestTop250AuthFailurePropagates(t *testing.T) {
	api := &fakeAPI{top250: func(int, int) ([]javdb.Movie, error) { return nil, javdb.ErrAuthRequired }, detail: okDetail}
	m := NewMeta(api, nil)
	_, err := m.Ranking(context.Background(), RankTop250, PeriodAll, 1)
	if !errors.Is(err, javdb.ErrAuthRequired) {
		t.Fatalf("err = %v，应让宿主看到登录失效并保留旧快照", err)
	}
}

func TestOtherRankingsUnaffectedByAuthFailure(t *testing.T) {
	api := &fakeAPI{
		top250:   func(int, int) ([]javdb.Movie, error) { return nil, javdb.ErrAuthRequired },
		rankings: func(string) ([]javdb.Movie, error) { return movies(10, 1), nil },
		detail:   okDetail,
	}
	m := NewMeta(api, nil)
	if _, err := m.Ranking(context.Background(), RankTop250, PeriodAll, 1); !errors.Is(err, javdb.ErrAuthRequired) {
		t.Fatal(err)
	}
	if got, err := m.Ranking(context.Background(), RankCensored, "monthly", 1); err != nil || len(got) != 10 {
		t.Fatalf("日/周/月榜不应受 Top250 登录失效影响: %d %v", len(got), err)
	}
}

func TestRankingDeduplicatesAndSkipsInvalid(t *testing.T) {
	list := []javdb.Movie{
		{"id": "A1", "number": "ABC-001", "title": "一"},
		{"id": "A1", "number": "ABC-001", "title": "重复"},
		{"number": "ABC-002", "title": "缺 ID"},
		{"id": "A3"},
		{"id": "A4", "number": "ABC-004", "title": "四"},
	}
	api := &fakeAPI{rankings: func(string) ([]javdb.Movie, error) { return list, nil }, detail: okDetail}
	got, err := NewMeta(api, nil).Ranking(context.Background(), RankCensored, "daily", 1)
	if err != nil || len(got) != 2 || got[0].SourceID != "A1" || got[1].SourceID != "A4" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDetailFallsBackToRankingFieldsOnFailure(t *testing.T) {
	api := &fakeAPI{
		rankings: func(string) ([]javdb.Movie, error) { return movies(3, 1), nil },
		detail:   func(string) (javdb.Movie, error) { return nil, errors.New("HTTP 500") },
	}
	m := NewMeta(api, nil)
	if _, err := m.Ranking(context.Background(), RankCensored, "daily", 1); err != nil {
		t.Fatal(err)
	}
	d, err := m.Detail(context.Background(), "ID0002")
	if err != nil {
		t.Fatalf("榜单里有该条目时详情失败不应抛错，否则宿主榜单任务会整体失败: %v", err)
	}
	if d.SourceID != "ID0002" || d.Title == "" {
		t.Fatalf("%+v", d)
	}
}

func TestDetailFailsWhenNothingKnown(t *testing.T) {
	api := &fakeAPI{detail: func(string) (javdb.Movie, error) { return nil, errors.New("HTTP 500") }}
	if _, err := NewMeta(api, nil).Detail(context.Background(), "UNKNOWN"); err == nil {
		t.Fatal("既无详情也无榜单字段时应返回错误")
	}
}

func TestDetailSourceIDMatchesRequest(t *testing.T) {
	// 宿主要求 detail.SourceID == 条目 sourceId，否则整个榜单任务失败。
	api := &fakeAPI{detail: func(id string) (javdb.Movie, error) {
		return javdb.Movie{"id": id, "number": "ABC-001", "title": "t"}, nil
	}}
	d, err := NewMeta(api, nil).Detail(context.Background(), "ZZ9999")
	if err != nil || d.SourceID != "ZZ9999" {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestDetailIsCached(t *testing.T) {
	api := &fakeAPI{detail: okDetail}
	m := NewMeta(api, nil)
	for i := 0; i < 5; i++ {
		if _, err := m.Detail(context.Background(), "ID0001"); err != nil {
			t.Fatal(err)
		}
	}
	if api.detailCalls.Load() != 1 {
		t.Fatalf("详情应只请求 1 次，实际 %d", api.detailCalls.Load())
	}
}

func TestPrefetchWarmsDetailsConcurrentlyAndBounded(t *testing.T) {
	api := &fakeAPI{
		top250: func(page, _ int) ([]javdb.Movie, error) { return movies(25, 1), nil },
		detail: func(id string) (javdb.Movie, error) { time.Sleep(30 * time.Millisecond); return okDetail(id) },
	}
	m := NewMeta(api, nil)
	if _, err := m.Ranking(context.Background(), RankTop250, PeriodAll, 1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for api.detailCalls.Load() < 25 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if api.detailCalls.Load() != 25 {
		t.Fatalf("预取了 %d 项详情，应为 25", api.detailCalls.Load())
	}
	if p := api.peak.Load(); p < 2 || p > prefetchWorkers {
		t.Fatalf("预取并发峰值 = %d，应在 2..%d", p, prefetchWorkers)
	}
	// 预取后宿主串行取详情应全部命中缓存，不再请求上游。
	before := api.detailCalls.Load()
	for i := 1; i <= 25; i++ {
		if _, err := m.Detail(context.Background(), fmt.Sprintf("ID%04d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if api.detailCalls.Load() != before {
		t.Fatalf("预取后不应再请求上游: %d → %d", before, api.detailCalls.Load())
	}
}

func TestPrefetchDoesNotBlockRankingResponse(t *testing.T) {
	api := &fakeAPI{
		rankings: func(string) ([]javdb.Movie, error) { return movies(60, 1), nil },
		detail:   func(id string) (javdb.Movie, error) { time.Sleep(500 * time.Millisecond); return okDetail(id) },
	}
	m := NewMeta(api, nil)
	start := time.Now()
	if _, err := m.Ranking(context.Background(), RankCensored, "daily", 1); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 300*time.Millisecond {
		t.Fatalf("榜单响应被预取阻塞了 %v", time.Since(start))
	}
}

func TestPrefetchWarmsStreams(t *testing.T) {
	var lookups atomic.Int32
	site := &fakeSite{name: "jable", lookup: func(_ context.Context, code string) (*sites.Result, error) {
		lookups.Add(1)
		return &sites.Result{Site: "jable", PageURL: "https://x/" + code, StreamURL: "https://cdn/j.m3u8"}, nil
	}}
	streams := NewStreams([]sites.Site{site}, 0)
	api := &fakeAPI{rankings: func(string) ([]javdb.Movie, error) { return movies(6, 1), nil }, detail: okDetail}
	m := NewMeta(api, streams)
	if _, err := m.Ranking(context.Background(), RankCensored, "daily", 1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for lookups.Load() < 6 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if lookups.Load() != 6 {
		t.Fatalf("应预热 6 个番号，实际 %d", lookups.Load())
	}
	start := time.Now()
	if got := streams.Discover(context.Background(), "ABC-003"); len(got) != 1 || time.Since(start) > 30*time.Millisecond {
		t.Fatalf("预热后 discover 应直接命中缓存: %+v %v", got, time.Since(start))
	}
}

func TestImagePrefixCachedAndFailureBackoff(t *testing.T) {
	api := &fakeAPI{
		rankings: func(string) ([]javdb.Movie, error) { return movies(2, 1), nil },
		detail:   okDetail,
		startup: func() (map[string]jsonRaw, error) {
			return map[string]jsonRaw{"web_image_prefix": json.RawMessage(`"https://img.example.com"`)}, nil
		},
	}
	m := NewMeta(api, nil)
	m.Ranking(context.Background(), RankCensored, "daily", 1)
	m.Ranking(context.Background(), RankCensored, "weekly", 1)
	if api.startupCall.Load() != 1 {
		t.Fatalf("前缀应缓存，startup 请求 %d 次", api.startupCall.Load())
	}

	failing := &fakeAPI{
		rankings: func(string) ([]javdb.Movie, error) { return movies(2, 1), nil },
		detail:   okDetail,
		startup:  func() (map[string]jsonRaw, error) { return nil, errors.New("down") },
	}
	m2 := NewMeta(failing, nil)
	m2.Ranking(context.Background(), RankCensored, "daily", 1)
	m2.Ranking(context.Background(), RankCensored, "weekly", 1)
	if failing.startupCall.Load() != 1 {
		t.Fatalf("失败后短时间内不应重试，startup 请求 %d 次", failing.startupCall.Load())
	}
}

func TestStartupFailureDoesNotBreakRanking(t *testing.T) {
	api := &fakeAPI{
		rankings: func(string) ([]javdb.Movie, error) { return movies(5, 1), nil },
		detail:   okDetail,
		startup:  func() (map[string]jsonRaw, error) { return nil, errors.New("down") },
	}
	got, err := NewMeta(api, nil).Ranking(context.Background(), RankCensored, "daily", 1)
	if err != nil || len(got) != 5 {
		t.Fatalf("/startup 失败不应影响榜单: %d %v", len(got), err)
	}
}

func TestSearch(t *testing.T) {
	api := &fakeAPI{search: func(q string) ([]javdb.Movie, error) {
		if q != "abc" {
			t.Errorf("q = %q", q)
		}
		return movies(3, 1), nil
	}, detail: okDetail}
	got, total, err := NewMeta(api, nil).Search(context.Background(), "  abc  ", 1, 20)
	if err != nil || len(got) != 3 || total != 3 {
		t.Fatalf("len=%d total=%d err=%v", len(got), total, err)
	}
	empty, total, err := NewMeta(api, nil).Search(context.Background(), "   ", 1, 20)
	if err != nil || len(empty) != 0 || total != 0 {
		t.Fatalf("空查询应返回空: %v %d %v", empty, total, err)
	}
}

func TestSearchFullPageHintsMore(t *testing.T) {
	api := &fakeAPI{search: func(string) ([]javdb.Movie, error) { return movies(20, 1), nil }, detail: okDetail}
	_, total, _ := NewMeta(api, nil).Search(context.Background(), "x", 1, 20)
	if total <= 20 {
		t.Fatalf("满页时 total 应大于页大小以提示还有下一页: %d", total)
	}
}

func TestDetailAddsMissAVCoverOnlyFromCache(t *testing.T) {
	var lookups atomic.Int32
	site := &fakeSite{name: "missav", lookup: func(_ context.Context, code string) (*sites.Result, error) {
		lookups.Add(1)
		return &sites.Result{Site: "missav", PageURL: "https://x/" + code, StreamURL: "https://cdn/m.m3u8"}, nil
	}}
	streams := NewStreams([]sites.Site{site}, 0)
	api := &fakeAPI{detail: okDetail}
	m := NewMeta(api, streams)

	d, _ := m.Detail(context.Background(), "ID0007")
	for _, c := range d.Covers {
		if c == "https://fourhoi.com/abc-007/cover-n.jpg" {
			t.Fatal("没有 MissAV 命中缓存时不应加入它的封面")
		}
	}
	if lookups.Load() != 0 {
		t.Fatal("取封面不应触发上游查询")
	}

	streams.Discover(context.Background(), "ABC-007") // 写入命中缓存
	m.detailFlight = cache.New[javdb.Detail](16)      // 清掉详情缓存，强制重新生成
	d, _ = m.Detail(context.Background(), "ID0007")
	if len(d.Covers) == 0 || d.Covers[len(d.Covers)-1] != "https://fourhoi.com/abc-007/cover-n.jpg" {
		t.Fatalf("MissAV 命中后应作为最后兜底: %v", d.Covers)
	}
}
