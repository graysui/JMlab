package module

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHTTPDiscoveryPreservesPendingCandidates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"candidateId":"verified","protocol":"hls"}],"pending":true,"retryAfterMs":3000}`))
	}))
	defer srv.Close()
	c, err := NewHTTPModuleClient(&Manifest{ID: "pending-test", Name: "Pending test", Version: "1", Type: TypeStream, Transport: TransportConfig{Type: TransportHTTP, URL: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.DiscoverSources(context.Background(), "item", "title", ItemMovie, nil, nil)
	var pending *DiscoveryPendingError
	if len(got) != 1 || got[0].CandidateID != "verified" || !errors.As(err, &pending) || pending.RetryAfter != 3*time.Second {
		t.Fatal(got, err)
	}
}
func TestInlineActionValidation(t *testing.T) {
	m := Manifest{ConfigSchema: map[string]ConfigField{"password": {Type: "password"}}, Actions: []ActionDescriptor{{ID: "login", Name: "Login", AfterField: "password"}}}
	if err := m.validateActions(); err != nil {
		t.Fatal(err)
	}
	m.ConfigSchema["password"] = ConfigField{Type: "password", Hidden: true}
	if m.validateActions() == nil {
		t.Fatal("hidden anchor accepted")
	}
	m.Actions[0].AfterField = "missing"
	if m.validateActions() == nil {
		t.Fatal("missing anchor accepted")
	}
}
