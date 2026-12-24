package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"javdbjav/internal/httpx"
	"javdbjav/internal/sites"
)

// fakeSite 是可编程的假站点。
type fakeSite struct {
	name    string
	lookup  func(ctx context.Context, code string) (*sites.Result, error)
	refresh func(ctx context.Context, page string) (*sites.Result, error)
	lookups atomic.Int32
}

func (f *fakeSite) Name() string { return f.name }
func (f *fakeSite) Lookup(ctx context.Context, code string) (*sites.Result, error) {
	f.lookups.Add(1)
	return f.lookup(ctx, code)
}
func (f *fakeSite) Refresh(ctx context.Context, page string) (*sites.Result, error) {
	if f.refresh == nil {
		return nil, errors.New("refresh 未设置")
	}
	return f.refresh(ctx, page)
}

func hit(site, stream string, chinese bool) func(context.Context, string) (*sites.Result, error) {
	return func(_ context.Context, code string) (*sites.Result, error) {
		return &sites.Result{Site: site, PageURL: "https://" + site + ".example/" + code, Code: code, StreamURL: stream, ChineseSub: chinese}, nil
	}
}

func miss(context.Context, string) (*sites.Result, error) { return nil, sites.ErrNotFound }

func TestDiscoverReturnsOnlySitesWithStreams(t *testing.T) {
	jable := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false)}
	missav := &fakeSite{name: "missav", lookup: miss}
	s := NewStreams([]sites.Site{jable, missav}, 0)
	got := s.Discover(context.Background(), "ABC-123")
	if len(got) != 1 || got[0].SiteName != "jable" || got[0].Label != "Jable" {
		t.Fatalf("%+v", got)
	}
}

func TestDiscoverReturnsEmptyWhenNothingFound(t *testing.T) {
	s := NewStreams([]sites.Site{&fakeSite{name: "jable", lookup: miss}, &fakeSite{name: "missav", lookup: miss}}, 0)
	if got := s.Discover(context.Background(), "ABC-123"); len(got) != 0 {
		t.Fatalf("没有资源时应返回空: %+v", got)
	}
}

func TestDiscoverSwallowsBlockedAndParseErrors(t *testing.T) {
	blocked := &fakeSite{name: "jable", lookup: func(context.Context, string) (*sites.Result, error) { return nil, httpx.ErrBlocked }}
	broken := &fakeSite{name: "missav", lookup: func(context.Context, string) (*sites.Result, error) { return nil, sites.ErrParse }}
	s := NewStreams([]sites.Site{blocked, broken}, 0)
	if got := s.Discover(context.Background(), "ABC-123"); len(got) != 0 {
		t.Fatalf("被拦和解析失败的站点不应出现: %+v", got)
	}
}

func TestDiscoverChineseSubtitleLabelAndOrder(t *testing.T) {
	jable := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false)}
	missav := &fakeSite{name: "missav", lookup: hit("missav", "https://cdn/m.m3u8", true)}
	s := NewStreams([]sites.Site{jable, missav}, 0)
	got := s.Discover(context.Background(), "ABC-123")
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if got[0].Label != "MissAV（中字）" || got[0].Language != "zh" {
		t.Errorf("中字版应排第一并带标签: %+v", got[0])
	}
	if got[1].Label != "Jable" || got[1].Language != "" {
		t.Errorf("%+v", got[1])
	}
}

func TestDiscoverReturnsAtMostOneCandidatePerSite(t *testing.T) {
	s := NewStreams([]sites.Site{&fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", true)}}, 0)
	got := s.Discover(context.Background(), "ABC-123")
	if len(got) != 1 || got[0].ID != "jable" {
		t.Fatalf("%+v", got)
	}
}

func TestDiscoverMeetsBudgetWhenOneSiteIsSlow(t *testing.T) {
	slow := &fakeSite{name: "jable", lookup: func(ctx context.Context, _ string) (*sites.Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	fast := &fakeSite{name: "missav", lookup: hit("missav", "https://cdn/m.m3u8", false)}
	s := NewStreams([]sites.Site{slow, fast}, 0)
	start := time.Now()
	got := s.Discover(context.Background(), "ABC-123")
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("耗时 %v，超过宿主 2 秒上限", elapsed)
	}
	if len(got) != 1 || got[0].SiteName != "missav" {
		t.Fatalf("慢站点超时时快站点仍应返回: %+v", got)
	}
}

func TestDiscoverRunsSitesInParallel(t *testing.T) {
	var running, peak atomic.Int32
	mk := func(name string) *fakeSite {
		return &fakeSite{name: name, lookup: func(_ context.Context, code string) (*sites.Result, error) {
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(100 * time.Millisecond)
			running.Add(-1)
			return &sites.Result{Site: name, PageURL: "https://x/" + code, StreamURL: "https://cdn/" + name + ".m3u8"}, nil
		}}
	}
	s := NewStreams([]sites.Site{mk("jable"), mk("missav")}, 0)
	start := time.Now()
	s.Discover(context.Background(), "ABC-123")
	if peak.Load() != 2 {
		t.Errorf("两站应并行查询，峰值并发 = %d", peak.Load())
	}
	if time.Since(start) > 180*time.Millisecond {
		t.Errorf("并行耗时应接近单站耗时，实际 %v", time.Since(start))
	}
}

func TestDiscoverIgnoresUnrecognizedCode(t *testing.T) {
	f := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false)}
	s := NewStreams([]sites.Site{f}, 0)
	if got := s.Discover(context.Background(), "没有番号"); got != nil {
		t.Fatalf("%+v", got)
	}
	if f.lookups.Load() != 0 {
		t.Error("无法识别的番号不应请求站点")
	}
}

func TestDiscoverNormalizesCodeBeforeLookup(t *testing.T) {
	var seen []string
	var mu sync.Mutex
	f := &fakeSite{name: "jable", lookup: func(_ context.Context, code string) (*sites.Result, error) {
		mu.Lock()
		seen = append(seen, code)
		mu.Unlock()
		return nil, sites.ErrNotFound
	}}
	s := NewStreams([]sites.Site{f}, 0)
	s.Discover(context.Background(), "ABC-123-C")
	if len(seen) != 1 || seen[0] != "abc-123" {
		t.Fatalf("seen = %v", seen)
	}
}

func TestHitAndMissAreCachedSeparately(t *testing.T) {
	now := time.Unix(1000, 0)
	jable := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false)}
	missav := &fakeSite{name: "missav", lookup: miss}
	s := NewStreams([]sites.Site{jable, missav}, 0)
	s.cache = newClockedCache(&now)
	s.Discover(context.Background(), "ABC-123")
	s.Discover(context.Background(), "ABC-123")
	if jable.lookups.Load() != 1 || missav.lookups.Load() != 1 {
		t.Fatalf("缓存期内不应重复请求: jable=%d missav=%d", jable.lookups.Load(), missav.lookups.Load())
	}
	now = now.Add(3 * time.Minute) // 未命中缓存 2 分钟已过，命中缓存 10 分钟未过
	s.Discover(context.Background(), "ABC-123")
	if jable.lookups.Load() != 1 {
		t.Errorf("命中缓存 10 分钟内不应重查: %d", jable.lookups.Load())
	}
	if missav.lookups.Load() != 2 {
		t.Errorf("未命中缓存 2 分钟后应重查: %d", missav.lookups.Load())
	}
	now = now.Add(8 * time.Minute) // 累计 11 分钟，命中缓存也过期
	s.Discover(context.Background(), "ABC-123")
	if jable.lookups.Load() != 2 {
		t.Errorf("命中缓存过期后应重查: %d", jable.lookups.Load())
	}
}

func TestConcurrentDiscoverMergesUpstreamCalls(t *testing.T) {
	release := make(chan struct{})
	f := &fakeSite{name: "jable", lookup: func(ctx context.Context, code string) (*sites.Result, error) {
		<-release
		return &sites.Result{Site: "jable", PageURL: "https://x/" + code, StreamURL: "https://cdn/j.m3u8"}, nil
	}}
	s := NewStreams([]sites.Site{f}, 0)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Discover(context.Background(), "ABC-123")
		}()
	}
	time.Sleep(60 * time.Millisecond)
	close(release)
	wg.Wait()
	if f.lookups.Load() != 1 {
		t.Fatalf("同一番号并发应合并成 1 次上游请求，实际 %d", f.lookups.Load())
	}
}

func TestPayloadHoldsPageNotStreamURL(t *testing.T) {
	const stream = "https://cdn.example/secret/token123/index.m3u8?sig=abcdef"
	f := &fakeSite{name: "jable", lookup: hit("jable", stream, false)}
	s := NewStreams([]sites.Site{f}, 0)
	got := s.Discover(context.Background(), "ABC-123")
	if len(got) != 1 {
		t.Fatal("应有 1 个候选")
	}
	if strings.Contains(got[0].Payload, "token123") || strings.Contains(got[0].Payload, "sig=") || strings.Contains(got[0].Payload, ".m3u8") {
		t.Fatalf("payload 不能含流地址: %s", got[0].Payload)
	}
	var p candidatePayload
	if err := json.Unmarshal([]byte(got[0].Payload), &p); err != nil || p.Page == "" || p.Code != "abc-123" {
		t.Fatalf("payload = %s err=%v", got[0].Payload, err)
	}
}

func TestResolveUsesCacheThenRefreshesWhenExpired(t *testing.T) {
	now := time.Unix(1000, 0)
	var refreshes atomic.Int32
	f := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/old.m3u8", false)}
	f.refresh = func(_ context.Context, page string) (*sites.Result, error) {
		refreshes.Add(1)
		return &sites.Result{Site: "jable", PageURL: page, StreamURL: "https://cdn/new.m3u8"}, nil
	}
	s := NewStreams([]sites.Site{f}, 0)
	s.cache = newClockedCache(&now)
	cand := s.Discover(context.Background(), "ABC-123")[0]

	r, err := s.Resolve(context.Background(), cand.ID, cand.Payload)
	if err != nil || r.StreamURL != "https://cdn/old.m3u8" {
		t.Fatalf("缓存命中应直接复用: %+v %v", r, err)
	}
	if refreshes.Load() != 0 {
		t.Fatal("缓存命中不应调用 Refresh")
	}
	now = now.Add(11 * time.Minute)
	r, err = s.Resolve(context.Background(), cand.ID, cand.Payload)
	if err != nil || r.StreamURL != "https://cdn/new.m3u8" {
		t.Fatalf("缓存过期后应用页面地址重取: %+v %v", r, err)
	}
	if refreshes.Load() != 1 {
		t.Fatalf("Refresh 次数 = %d", refreshes.Load())
	}
}

func TestResolveRejectsTamperedOrMismatchedPayload(t *testing.T) {
	f := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false), refresh: func(context.Context, string) (*sites.Result, error) {
		t.Error("无效引用不应触发 Refresh")
		return nil, nil
	}}
	s := NewStreams([]sites.Site{f}, 0)
	cases := map[string][2]string{
		"空 payload":   {"jable", ""},
		"非 JSON":      {"jable", "not json"},
		"缺页面地址":       {"jable", `{"s":"jable","c":"abc-123"}`},
		"候选 ID 与站点不符": {"missav", `{"s":"jable","p":"https://jable.tv/videos/abc-123/","c":"abc-123"}`},
		"未启用站点":       {"jable", `{"s":"nowhere","p":"https://x/y","c":"abc-123"}`},
	}
	for name, c := range cases {
		if _, err := s.Resolve(context.Background(), c[0], c[1]); err == nil {
			t.Errorf("%s：应被拒绝", name)
		}
	}
}

func TestResolveDoesNotServeCacheForDifferentPage(t *testing.T) {
	f := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/cached.m3u8", false)}
	var refreshed atomic.Bool
	f.refresh = func(_ context.Context, page string) (*sites.Result, error) {
		refreshed.Store(true)
		return &sites.Result{Site: "jable", PageURL: page, StreamURL: "https://cdn/other.m3u8"}, nil
	}
	s := NewStreams([]sites.Site{f}, 0)
	s.Discover(context.Background(), "ABC-123")
	payload, _ := json.Marshal(candidatePayload{Site: "jable", Page: "https://jable.tv/videos/zzz-999/", Code: "abc-123"})
	r, err := s.Resolve(context.Background(), "jable", string(payload))
	if err != nil || r.StreamURL != "https://cdn/other.m3u8" || !refreshed.Load() {
		t.Fatalf("页面地址不一致时不得返回别的页面的缓存: %+v %v", r, err)
	}
}

func TestResolvePropagatesRefreshFailure(t *testing.T) {
	f := &fakeSite{name: "jable", lookup: miss, refresh: func(context.Context, string) (*sites.Result, error) { return nil, httpx.ErrBlocked }}
	s := NewStreams([]sites.Site{f}, 0)
	payload, _ := json.Marshal(candidatePayload{Site: "jable", Page: "https://jable.tv/videos/abc-123/", Code: "abc-123"})
	if _, err := s.Resolve(context.Background(), "jable", string(payload)); !errors.Is(err, httpx.ErrBlocked) {
		t.Fatalf("err = %v", err)
	}
}

func TestExpiryDefaultsAndConfigurable(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := NewStreams(nil, 0)
	s.now = func() time.Time { return now }
	if got := s.expiryFor("https://cdn/x.m3u8"); !got.Equal(now.Add(120 * time.Minute)) {
		t.Errorf("默认应为 120 分钟，得到 %v", got.Sub(now))
	}
	s2 := NewStreams(nil, 30*time.Minute)
	s2.now = func() time.Time { return now }
	if got := s2.expiryFor("https://cdn/x.m3u8"); !got.Equal(now.Add(30 * time.Minute)) {
		t.Errorf("配置 30 分钟，得到 %v", got.Sub(now))
	}
	s3 := NewStreams(nil, 5*time.Second)
	s3.now = func() time.Time { return now }
	if got := s3.expiryFor("https://cdn/x.m3u8"); !got.Equal(now.Add(time.Minute)) {
		t.Errorf("最小 1 分钟，得到 %v", got.Sub(now))
	}
}

func TestExpiryTakesEarlierOfConfiguredAndRealExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s := NewStreams(nil, 120*time.Minute)
	s.now = func() time.Time { return now }
	real := now.Add(20 * time.Minute).Unix()
	got := s.expiryFor("https://cdn/x.m3u8?expires=" + itoa(real))
	if !got.Equal(now.Add(20 * time.Minute)) {
		t.Errorf("真实过期更早时应取真实值，得到 %v", got.Sub(now))
	}
	later := now.Add(6 * time.Hour).Unix()
	got = s.expiryFor("https://cdn/x.m3u8?expires=" + itoa(later))
	if !got.Equal(now.Add(120 * time.Minute)) {
		t.Errorf("配置更早时应取配置值，得到 %v", got.Sub(now))
	}
}

func TestExpiryFromURLRejectsBogusValues(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	for _, raw := range []string{
		"https://cdn/x.m3u8",
		"https://cdn/x.m3u8?t=abc",
		"https://cdn/x.m3u8?expires=-5",
		"https://cdn/x.m3u8?expires=" + itoa(now.Add(-time.Hour).Unix()),        // 已过期
		"https://cdn/x.m3u8?expires=" + itoa(now.Add(1000*24*time.Hour).Unix()), // 过远
		"https://cdn/x.m3u8?expires=99999999999999999999999999",                 // 溢出
		"::not a url::",
	} {
		if _, ok := expiryFromURL(raw, now); ok {
			t.Errorf("%q 不应解析出过期时间", raw)
		}
	}
	// 毫秒时间戳折算为秒。
	ms := now.Add(15*time.Minute).Unix() * 1000
	if got, ok := expiryFromURL("https://cdn/x.m3u8?exp="+itoa(ms), now); !ok || !got.Equal(now.Add(15*time.Minute)) {
		t.Errorf("毫秒时间戳应折算: %v %v", got, ok)
	}
}

func TestProbeReportsHealth(t *testing.T) {
	f := &fakeSite{name: "jable", lookup: hit("jable", "https://cdn/j.m3u8", false)}
	f.refresh = func(_ context.Context, page string) (*sites.Result, error) {
		return &sites.Result{Site: "jable", PageURL: page, StreamURL: "https://cdn/j.m3u8"}, nil
	}
	s := NewStreams([]sites.Site{f}, 0)
	payload, _ := json.Marshal(candidatePayload{Site: "jable", Page: "https://jable.tv/videos/abc-123/", Code: "abc-123"})
	if ok, status, errText := s.Probe(context.Background(), "jable", string(payload)); !ok || status != 200 || errText != "" {
		t.Errorf("ok=%v status=%d err=%q", ok, status, errText)
	}
	f.refresh = func(context.Context, string) (*sites.Result, error) { return nil, httpx.ErrBlocked }
	s2 := NewStreams([]sites.Site{f}, 0)
	if ok, _, errText := s2.Probe(context.Background(), "jable", string(payload)); ok || errText == "" {
		t.Errorf("被拦时应不健康并带原因: ok=%v err=%q", ok, errText)
	}
}

func TestSafeTextStripsQuery(t *testing.T) {
	got := safeText(errors.New("Get https://cdn/x.m3u8?sig=SECRETTOKEN: boom"))
	if strings.Contains(got, "SECRETTOKEN") {
		t.Errorf("错误文本不应含查询串中的令牌: %q", got)
	}
}

func TestWarmFillsCacheAndDeduplicates(t *testing.T) {
	f := &fakeSite{name: "jable", lookup: func(_ context.Context, code string) (*sites.Result, error) {
		time.Sleep(40 * time.Millisecond)
		return &sites.Result{Site: "jable", PageURL: "https://x/" + code, StreamURL: "https://cdn/j.m3u8"}, nil
	}}
	s := NewStreams([]sites.Site{f}, 0)
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Warm(context.Background(), "ABC-123", sem)
		}()
	}
	wg.Wait()
	// Wait for the one shared queued job, then check that Discover is cached.
	if r := s.lookup(context.Background(), f, "abc-123"); r.err != nil || r.res == nil {
		t.Fatal(r.err)
	}
	if f.lookups.Load() != 1 {
		t.Fatalf("同一番号预热应只请求 1 次，实际 %d", f.lookups.Load())
	}
	start := time.Now()
	got := s.Discover(context.Background(), "ABC-123")
	if len(got) != 1 || time.Since(start) > 30*time.Millisecond {
		t.Errorf("预热后 discover 应直接命中缓存: %+v 耗时 %v", got, time.Since(start))
	}
}
