package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type imageTicket struct {
	Session string `json:"s"`
	Item    string `json:"i"`
	Type    string `json:"t"`
	Version string `json:"v"`
	Expires int64  `json:"e"`
}

// ImageTag lets native clients load images without attaching authorization
// headers. The ticket grants only this image and carries no session token.
func (s *Service) ImageTag(ctx context.Context, itemID, imageType, version string) string {
	p, ok := PrincipalFromContext(ctx)
	if !ok || p.SessionID == "" || len(s.cfg.MasterKey) < 32 {
		return version
	}
	payload, _ := json.Marshal(imageTicket{Session: p.SessionID, Item: itemID, Type: strings.ToLower(imageType), Version: version, Expires: time.Now().UTC().Truncate(time.Hour).Add(24 * time.Hour).Unix()})
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return "img1." + encoded + "." + s.imageSignature(encoded)
}

func (s *Service) imageSignature(value string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.MasterKey))
	mac.Write([]byte("jmlab-image-v1\x00" + value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// RequireImageAuth always rechecks the session. The image handler must still
// enforce current media/library permissions; tags cannot grant API access.
func (s *Service) RequireImageAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token, _ := tokenFromRequest(r); token != "" {
			s.RequireAuth(next).ServeHTTP(w, r)
			return
		}
		tag := r.URL.Query().Get("tag")
		if tag == "" {
			tag = r.URL.Query().Get("Tag")
		}
		parts := strings.Split(tag, ".")
		if len(s.cfg.MasterKey) < 32 || len(tag) > 4096 || len(parts) != 3 || parts[0] != "img1" || !hmac.Equal([]byte(parts[2]), []byte(s.imageSignature(parts[1]))) {
			writeError(w, r, http.StatusUnauthorized, "AUTH_REQUIRED", "请刷新媒体列表或重新登录后加载图片")
			return
		}
		payload, err := base64.RawURLEncoding.DecodeString(parts[1])
		var ticket imageTicket
		if err != nil || json.Unmarshal(payload, &ticket) != nil || ticket.Item != chi.URLParam(r, "itemID") || ticket.Type != strings.ToLower(chi.URLParam(r, "imageType")) || ticket.Expires <= time.Now().Unix() || r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, r, http.StatusUnauthorized, "INVALID_IMAGE_TAG", "图片授权无效或已过期，请刷新媒体列表")
			return
		}
		session, err := s.store.getSession(r.Context(), "s.id", ticket.Session)
		if err != nil {
			writeError(w, r, http.StatusUnauthorized, "INVALID_SESSION", "登录已失效，请重新登录")
			return
		}
		principal := Principal{SessionID: session.ID, User: session.User}
		ctx := context.WithValue(r.Context(), principalContextKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
