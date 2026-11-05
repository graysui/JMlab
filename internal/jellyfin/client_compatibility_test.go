package jellyfin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestNativeClientFirstLoginNextUpAndScopedPosters(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := repository.Open(ctx, "sqlite://"+filepath.ToSlash(filepath.Join(root, "client.db")), "../../migrations", nil)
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
	user, err := store.CreateUser(ctx, "new-viewer", "New Viewer", hash, "Viewer")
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
			t.Fatalf("%s %s: %d %s", method, strings.Split(path, "?")[0], w.Code, w.Body.String())
		}
		return w
	}
	var login struct{ AccessToken string }
	if err := json.Unmarshal(request("POST", "/Users/AuthenticateByName", "", `{"Username":"new-viewer","Pw":"test-password"}`, 200).Body.Bytes(), &login); err != nil || login.AccessToken == "" {
		t.Fatal("first login failed", err)
	}
	readNext := func(path string) []BaseItemDto {
		t.Helper()
		var result struct{ Items []BaseItemDto }
		if err := json.Unmarshal(request("GET", path, login.AccessToken, "", 200).Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Items == nil {
			t.Fatal("NextUp must return an array for an empty account")
		}
		return result.Items
	}
	if items := readNext("/Shows/NextUp?UserId=" + user.ID); len(items) != 0 {
		t.Fatal(items)
	}
	request("GET", "/Shows/NextUp?UserId=another-user", login.AccessToken, "", 403)
	request("GET", "/Shows/NextUp", "", "", 401)
	for _, item := range []struct {
		id, kind, parent string
		index            int
	}{{"show", "series", "", 0}, {"season", "season", "show", 1}, {"ep1", "episode", "season", 1}, {"ep2", "episode", "season", 2}} {
		var parent any
		if item.parent != "" {
			parent = item.parent
		}
		exec(`INSERT INTO media_items(id,code,raw_code,source_url,title,item_type,parent_id,index_number,is_adult,created_at,updated_at) VALUES (?,?,'','',?,?,?,?,0,'now','now')`, item.id, item.id, item.id, item.kind, parent, item.index)
		exec(`INSERT INTO library_items(library_id,item_id,created_at) VALUES ('library-default',?,'now')`, item.id)
	}
	if items := readNext("/Shows/NextUp"); len(items) != 0 {
		t.Fatal("unstarted show suggested", items)
	}
	exec(`INSERT INTO user_item_states(user_id,item_id,is_watched,last_played_at,created_at,updated_at) VALUES (?, 'ep1',1,'2026-11-05','now','now')`, user.ID)
	if items := readNext("/Shows/NextUp?Limit=1"); len(items) != 1 || items[0].Id != "ep2" || items[0].SeriesId != "show" {
		t.Fatal(items)
	}
	if items := readNext("/Shows/NextUp?StartIndex=1"); len(items) != 0 {
		t.Fatal("pagination ignored", items)
	}

	var item BaseItemDto
	if err := json.Unmarshal(request("GET", "/Items/ep2", login.AccessToken, "", 200).Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	tag := item.ImageTags["Primary"]
	if !strings.HasPrefix(tag, "img1.") || strings.Contains(tag, login.AccessToken) {
		t.Fatal("poster tag is not a scoped ticket")
	}
	poster := "/Items/ep2/Images/Primary?tag=" + url.QueryEscape(tag)
	request(http.MethodGet, poster, "", "", 200)
	request(http.MethodHead, poster, "", "", 200)
	request("GET", "/Items/ep2/Images/Primary", "", "", 401)
	request("GET", strings.Replace(poster, "/ep2/", "/ep1/", 1), "", "", 401)
	request("GET", strings.Replace(poster, "/Primary?", "/Backdrop?", 1), "", "", 401)
	request("GET", "/Items/ep2/Images/Primary?tag="+url.QueryEscape(tag+"x"), "", "", 401)
	request("GET", "/Items/ep2?api_key="+url.QueryEscape(tag), "", "", 401)
	exec(`DELETE FROM library_items WHERE item_id='ep2'`)
	request("GET", poster, "", "", 404)
	if items := readNext("/Shows/NextUp"); len(items) != 0 {
		t.Fatal("invisible next episode leaked", items)
	}
	exec(`INSERT INTO library_items(library_id,item_id,created_at) VALUES ('library-default','ep2','now')`)
	exec(`UPDATE users SET status='disabled' WHERE id=?`, user.ID)
	request("GET", poster, "", "", 401)
	exec(`UPDATE users SET status='active' WHERE id=?`, user.ID)
	exec(`UPDATE sessions SET revoked_at='now' WHERE user_id=?`, user.ID)
	request("GET", poster, "", "", 401)
}
