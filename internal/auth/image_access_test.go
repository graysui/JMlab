package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/graysui/JMlab/internal/config"
)

func TestImageTicketExpiryAndSessionExpiry(t *testing.T) {
	db := bootstrapTestDatabase(t)
	s := NewService(db, config.Config{MasterKey: strings.Repeat("key-", 16)}, nil)
	u, err := s.store.CreateUser(context.Background(), "viewer", "Viewer", "unused-hash", "Viewer")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := s.store.CreateSession(context.Background(), u, "test", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), principalContextKey{}, Principal{SessionID: session.ID, User: u})
	valid := s.ImageTag(ctx, "item", "Primary", "version")
	parts := strings.Split(valid, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var ticket imageTicket
	if err := json.Unmarshal(payload, &ticket); err != nil {
		t.Fatal(err)
	}
	ticket.Expires = time.Now().Add(-time.Second).Unix()
	payload, _ = json.Marshal(ticket)
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	expired := "img1." + encoded + "." + s.imageSignature(encoded)
	router := chi.NewRouter()
	router.With(s.RequireImageAuth).Get("/Items/{itemID}/Images/{imageType}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFromContext(r.Context())
		if !ok || p.User.ID != u.ID || p.RawToken != "" {
			t.Error("scoped ticket must supply identity without a bearer token")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	check := func(tag string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/Items/item/Images/Primary?tag="+url.QueryEscape(tag), nil))
		if w.Code != want {
			t.Fatalf("status = %d, want %d", w.Code, want)
		}
	}
	check(valid, http.StatusNoContent)
	check(expired, http.StatusUnauthorized)
	if _, err := db.DB().Exec("UPDATE sessions SET expires_at=? WHERE id=?", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), session.ID); err != nil {
		t.Fatal(err)
	}
	check(valid, http.StatusUnauthorized)
}
