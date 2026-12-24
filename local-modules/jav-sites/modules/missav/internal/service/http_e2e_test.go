package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"javsites/modules/missav/internal/missav"
	"javsites/pkg/httpx"
	"javsites/pkg/jmlab"
	"javsites/pkg/mirrors"
)

func TestHTTPWireProtocolFullFlow(t *testing.T) {
	// 搭建假 MissAV 站点（返回 7 个分类、详情与主清单 + 1080p 子清单）
	web := &stubWeb{pages: map[string]*httpx.Response{
		"https://missav.ai/cn/today-hot":                  pageHTML(listPage1),
		"https://missav.ai/cn/weekly-hot":                 pageHTML(listPage1),
		"https://missav.ai/cn/new":                        pageHTML(listPage1),
		"https://missav.ai/cn/release":                    pageHTML(listPage1),
		"https://missav.ai/cn/chinese-subtitle":           pageHTML(listPage1),
		"https://missav.ai/cn/uncensored-leak":            pageHTML(listPage1),
		"https://missav.ai/cn/uncensored":                 pageHTML(listPage1),
		"https://missav.ai/cn/search/ABC-001":             pageHTML(listPage1),
		"https://missav.ai/cn/abc-001-chinese-subtitle":   pageHTML(detailABC001),
		"https://surrit.com/u1/1080p/video.m3u8":          {Status: 200, Body: []byte("#EXTM3U\n#EXTINF:10,\n0.ts\n")},
	}}

	srv := jmlab.NewServer("wire-token", t.TempDir(), func(raw map[string]any, _ *httpx.Governor, j *jmlab.Journal) (string, jmlab.Runtime, error) {
		cfg := ParseConfig(raw)
		return cfg.Fingerprint(), NewRuntime(cfg, missav.NewClient(web, mirrors.New(cfg.Mirrors, missav.DefaultMirrors)), j), nil
	})
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cfgHdr := base64.StdEncoding.EncodeToString([]byte(`{"missavMirror":"missav.ai","streamTtlMinutes":60}`))
	call := func(method, path string, body any, dst any) int {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req, err := http.NewRequest(method, ts.URL+path, &buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer wire-token")
		req.Header.Set("X-JMlab-Module-Config", cfgHdr)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if dst != nil && resp.StatusCode == 200 {
			if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
				t.Fatalf("%s %s decode: %v", method, path, err)
			}
		}
		return resp.StatusCode
	}

	// 1. caps
	var caps jmlab.Capabilities
	if st := call("GET", "/api/v1/caps", nil, &caps); st != 200 || !caps.SupportsStreams || len(caps.AvailableRankingTypes) != 7 {
		t.Fatalf("caps 异常: status=%d caps=%+v", st, caps)
	}

	// 2. 7 个榜单全部走通
	for _, id := range missav.RankingIDs() {
		var r jmlab.RankingsResponse
		if st := call("POST", "/api/v1/rankings", jmlab.RankingsRequest{RankingType: id, Period: "all", Page: 1}, &r); st != 200 || len(r.Items) != 2 || r.RankingType != id {
			t.Fatalf("榜单 %s 失败: status=%d res=%+v", id, st, r)
		}
	}

	// 3. search + detail
	var sr jmlab.SearchResponse
	if st := call("POST", "/api/v1/search", jmlab.SearchRequest{Query: "ABC-001", ItemType: "movie", Page: 1}, &sr); st != 200 || len(sr.Items) != 2 {
		t.Fatalf("search 失败: status=%d res=%+v", st, sr)
	}
	var det jmlab.MediaDetail
	if st := call("POST", "/api/v1/detail", jmlab.DetailRequest{SourceID: "abc-001-chinese-subtitle"}, &det); st != 200 || det.SourceID != "abc-001-chinese-subtitle" {
		t.Fatalf("detail 失败: status=%d res=%+v", st, det)
	}

	// 4. discover -> resolve -> probe
	var disc jmlab.DiscoverResponse
	if st := call("POST", "/api/v1/stream/discover", jmlab.DiscoverRequest{ProviderIDs: det.ProviderIDs}, &disc); st != 200 || len(disc.Candidates) != 1 {
		t.Fatalf("discover 失败: status=%d res=%+v", st, disc)
	}
	var resolved jmlab.ResolvedStream
	if st := call("POST", "/api/v1/stream/resolve", jmlab.ResolveRequest{
		CandidateID:      disc.Candidates[0].CandidateID,
		EncryptedPayload: disc.Candidates[0].EncryptedPayload,
	}, &resolved); st != 200 || resolved.StreamURL != "https://surrit.com/u1/1080p/video.m3u8" {
		t.Fatalf("resolve 失败: status=%d res=%+v", st, resolved)
	}
	var probe jmlab.ProbeResponse
	if st := call("POST", "/api/v1/stream/probe", jmlab.ProbeRequest{
		CandidateID:      disc.Candidates[0].CandidateID,
		EncryptedPayload: disc.Candidates[0].EncryptedPayload,
	}, &probe); st != 200 || !probe.Healthy {
		t.Fatalf("probe 失败: status=%d res=%+v", st, probe)
	}

	// 5. actions/check & actions/logs
	var checkRes jmlab.ActionResult
	if st := call("POST", "/api/v1/actions/check", jmlab.ActionRequest{Input: map[string]any{}}, &checkRes); st != 200 || checkRes.Values["status"] != "正常" {
		t.Fatalf("check 动作失败: status=%d res=%+v", st, checkRes)
	}
	var logsRes jmlab.ActionResult
	if st := call("POST", "/api/v1/actions/logs", jmlab.ActionRequest{Input: map[string]any{}}, &logsRes); st != 200 || logsRes.Message == "" {
		t.Fatalf("logs 动作失败: status=%d res=%+v", st, logsRes)
	}
}
