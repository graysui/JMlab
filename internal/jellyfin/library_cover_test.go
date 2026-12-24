package jellyfin

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/graysui/JMlab/internal/auth"
	"github.com/graysui/JMlab/internal/catalog"
	"github.com/graysui/JMlab/internal/config"
	imagecache "github.com/graysui/JMlab/internal/image"
	"github.com/graysui/JMlab/internal/repository"
	"github.com/graysui/JMlab/internal/userdata"
)

func TestLibraryCoverRasterFallbackAndDynamicTag(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := repository.Open(ctx, "sqlite://"+filepath.ToSlash(filepath.Join(root, "jf.db")), "../../migrations", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := config.Config{DataDir: root, MasterKey: strings.Repeat("test", 16)}
	a := auth.NewService(db, cfg, nil)
	store := auth.NewStore(db)
	hash, err := auth.HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "viewer", "Viewer", hash, "Viewer")
	if err != nil {
		t.Fatal(err)
	}
	c := catalog.NewService(db, a, nil)
	if err := c.EnsureDefaultLibrary(ctx, ""); err != nil {
		t.Fatal(err)
	}
	j := NewService(db, cfg, a, c, userdata.NewService(db, a))
	j.SetImageService(imagecache.NewService(db, a, cfg, nil))
	router := chi.NewRouter()
	j.RegisterProtocolRoutes(router)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.DB().Exec(db.Rebind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("X-Emby-Token", token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}

	var login struct{ AccessToken string }
	if err := json.Unmarshal(request("POST", "/Users/AuthenticateByName", "", `{"Username":"viewer","Pw":"test-password"}`, 200).Body.Bytes(), &login); err != nil || login.AccessToken == "" {
		t.Fatal("login failed", err)
	}
	readViews := func() []BaseItemDto {
		t.Helper()
		var res struct{ Items []BaseItemDto }
		if err := json.Unmarshal(request("GET", "/Users/"+user.ID+"/Views", login.AccessToken, "", 200).Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res.Items
	}

	emptyViews := readViews()
	if len(emptyViews) != 1 {
		t.Fatalf("expected 1 default view, got %d", len(emptyViews))
	}
	emptyTag := emptyViews[0].ImageTags["Primary"]
	if emptyTag == "" {
		t.Fatal("expected Primary ImageTag on empty library")
	}

	// Empty library must return a valid raster PNG (never SVG), and HEAD returns empty body with Content-Length.
	emptyImg := request("GET", "/Items/"+emptyViews[0].Id+"/Images/Primary?tag="+url.QueryEscape(emptyTag), "", "", 200)
	if ct := emptyImg.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("expected image/png fallback for empty library, got %q", ct)
	}
	if emptyImg.Body.Len() == 0 || emptyImg.Header().Get("Content-Length") == "" {
		t.Fatalf("expected non-empty PNG body and Content-Length header")
	}
	headResp := request("HEAD", "/Items/"+emptyViews[0].Id+"/Images/Primary?tag="+url.QueryEscape(emptyTag), "", "", 200)
	if headResp.Body.Len() != 0 {
		t.Fatalf("expected empty body for HEAD, got %d bytes", headResp.Body.Len())
	}

	// Prepare two library items: first item image errored, second item has valid cached 800x400 PNG.
	exec(`INSERT INTO media_items(id,code,raw_code,title,source_url,item_type,is_adult,created_at,updated_at) VALUES ('item-broken','BRK-1','BRK-1','Broken','', 'movie',0,'now','now')`)
	exec(`INSERT INTO media_items(id,code,raw_code,title,source_url,item_type,is_adult,created_at,updated_at) VALUES ('item-ok','OK-1','OK-1','Valid','', 'movie',0,'now','now')`)
	exec(`INSERT INTO library_items(library_id,item_id,position,created_at) VALUES ('library-default','item-broken',0,'now')`)
	exec(`INSERT INTO library_items(library_id,item_id,position,created_at) VALUES ('library-default','item-ok',1,'now')`)
	exec(`INSERT INTO item_images(id,item_id,image_type,source_url,cache_key,mime_type,width,height,status,sort_order,source_priority,created_at,updated_at) VALUES ('img-err','item-broken','poster','https://example.test/err','missing-cache','image/png',400,600,'error',0,0,'now','now')`)

	sampleImg := image.NewRGBA(image.Rect(0, 0, 80, 40))
	draw.Draw(sampleImg, sampleImg.Bounds(), &image.Uniform{C: color.RGBA{R: 220, G: 38, B: 38, A: 255}}, image.Point{}, draw.Src)
	var sampleBuf bytes.Buffer
	if err := png.Encode(&sampleBuf, sampleImg); err != nil {
		t.Fatal(err)
	}
	sampleBytes := sampleBuf.Bytes()
	cacheDir := filepath.Join(root, "cache", "images")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "ok-cache-key"), sampleBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO item_images(id,item_id,image_type,source_url,cache_key,mime_type,width,height,status,sort_order,source_priority,created_at,updated_at) VALUES ('img-ok','item-ok','poster','https://example.test/ok','ok-cache-key','image/png',80,40,'ready',0,0,'now','now')`)

	populatedViews := readViews()
	newTag := populatedViews[0].ImageTags["Primary"]
	if newTag == "" || newTag == emptyTag {
		t.Fatalf("expected Primary ImageTag to change after adding library items (old=%q new=%q)", emptyTag, newTag)
	}
	if populatedViews[0].PrimaryImageAspectRatio == nil || *populatedViews[0].PrimaryImageAspectRatio < 1.9 || *populatedViews[0].PrimaryImageAspectRatio > 2.1 {
		t.Fatalf("expected aspect ratio ~2.0 from 80x40 cover, got %v", populatedViews[0].PrimaryImageAspectRatio)
	}

	popImg := request("GET", "/Items/"+populatedViews[0].Id+"/Images/Primary?tag="+url.QueryEscape(newTag), "", "", 200)
	if !bytes.Equal(popImg.Body.Bytes(), sampleBytes) {
		t.Fatalf("expected library cover to fall back to item-ok cached PNG (%d bytes), got %d bytes", len(sampleBytes), popImg.Body.Len())
	}
}
