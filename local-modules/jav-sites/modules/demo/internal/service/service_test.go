package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"javsites/pkg/jmlab"
)

// fixtureServer 用脱敏的最小响应模拟 archive.org 两个接口。
func fixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/advancedsearch.php", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"docs":[
			{"identifier":"sample_film","title":"Sample Film","year":1940,"downloads":100},
			{"identifier":"sex_sample","title":"Blocked Sample","year":1938,"downloads":999},
			{"identifier":"cartoon_sample","title":"Cartoon Sample","year":"1956","downloads":50}
		]}}`))
	})
	mux.HandleFunc("/metadata/sample_film", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"metadata":{"title":"Sample Film","date":"1940","description":"A sample.","creator":"Sample Director"},
			"files":[
				{"name":"sample film.ia.mp4","size":"1000","format":"h.264 IA","length":"60.5"},
				{"name":"sample film (1940).mp4","size":"5000","format":"h.264","length":"60.5"},
				{"name":"sample_film_512kb.mp4","size":"2000","format":"512Kb MPEG4","length":"60.5"},
				{"name":"sample_film.jpg","size":"10","format":"JPEG"}
			]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })
	return srv
}

func newRuntime(t *testing.T) *Runtime {
	t.Helper()
	_, rt, err := Factory(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rt.(*Runtime)
}

func TestRankingsFiltersBlocked(t *testing.T) {
	fixtureServer(t)
	rt := newRuntime(t)
	resp, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "popular", Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("expected 2 items after filtering, got %d", len(resp.Items))
	}
	if resp.Items[0].PosterURL == "" || !strings.Contains(resp.Items[0].PosterURL, "/services/img/sample_film") {
		t.Fatalf("poster missing: %+v", resp.Items[0])
	}
	if _, err := rt.Rankings(context.Background(), jmlab.RankingsRequest{RankingType: "nope"}); err == nil {
		t.Fatal("expected error for unknown ranking type")
	}
}

func TestDetailDiscoverResolve(t *testing.T) {
	fixtureServer(t)
	rt := newRuntime(t)
	detail, err := rt.Detail(context.Background(), jmlab.DetailRequest{SourceID: "sample_film"})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Sample Film" || len(detail.Images) != 1 {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	disc, err := rt.Discover(context.Background(), jmlab.DiscoverRequest{ProviderIDs: map[string]string{siteName: "sample_film"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(disc.Candidates) != 3 {
		t.Fatalf("expected 3 file candidates, got %d", len(disc.Candidates))
	}
	res, err := rt.Resolve(context.Background(), jmlab.ResolveRequest{
		CandidateID:      disc.Candidates[0].CandidateID,
		EncryptedPayload: disc.Candidates[0].EncryptedPayload,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.DirectPlay || res.RequiresProxy {
		t.Fatalf("expected direct play: %+v", res)
	}
	if !strings.Contains(res.StreamURL, "/download/sample_film/sample%20film%20%281940%29.mp4") {
		t.Fatalf("unexpected stream URL: %s", res.StreamURL)
	}
}

func TestPlayableFilesOrder(t *testing.T) {
	files := playableFiles([]metaFile{
		{Name: "a.ia.mp4", Size: "9000"},
		{Name: "a.mp4", Size: "100"},
		{Name: "a_sample.mp4", Size: "99999"},
		{Name: "a.ogv", Size: "5000"},
	})
	if len(files) != 3 || files[0].Name != "a.mp4" || files[1].Name != "a.ia.mp4" {
		t.Fatalf("unexpected order: %+v", files)
	}
}
