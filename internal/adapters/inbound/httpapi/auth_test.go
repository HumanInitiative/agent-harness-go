package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
)

// Tools authorize by the caller's key fingerprint, so the middleware must
// put exactly KeyFingerprint(key) into the request context.
func TestAPIKeyAuth_PutsTheKeyFingerprintInTheContext(t *testing.T) {
	key := strings.Repeat("r", 64)
	auth, err := NewAPIKeyAuth([]string{strings.Repeat("o", 64), key})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	h := auth.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = caller.KeyID(r.Context()) }))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat", nil)
	req.Header.Set(apiKeyHeader, key)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if got == "" || got != KeyFingerprint(key) || len(got) != 12 {
		t.Fatalf("context key id = %q, want %q", got, KeyFingerprint(key))
	}
}

func TestAPIKeyAuthWithScopes_AndRequireScope(t *testing.T) {
	chatOnly := strings.Repeat("c", 64)
	reviewer := strings.Repeat("v", 64)
	auth, err := NewAPIKeyAuthWithScopes(
		[]string{chatOnly, reviewer},
		map[string][]string{KeyFingerprint(chatOnly): {caller.ScopeChat}},
		[]string{KeyFingerprint(reviewer)},
	)
	if err != nil {
		t.Fatal(err)
	}
	protected := auth.Middleware(RequireScope(caller.ScopeCSRReview)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/csr/companies/new", nil)
	req1.Header.Set(apiKeyHeader, chatOnly)
	rec1 := httptest.NewRecorder()
	protected.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusForbidden || !strings.Contains(rec1.Body.String(), `"forbidden"`) {
		t.Fatalf("chat-only key must get 403 forbidden, got %d: %s", rec1.Code, rec1.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/csr/companies/new", nil)
	req2.Header.Set(apiKeyHeader, reviewer)
	rec2 := httptest.NewRecorder()
	protected.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("reviewer key should be allowed, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestClientIP_HonorsOnlyTrustedProxies(t *testing.T) {
	trusted, err := ParseTrustedProxies([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	untrustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	untrustedReq.RemoteAddr = "203.0.113.5:1234"
	untrustedReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := ClientIP(untrustedReq, trusted); got != "203.0.113.5" {
		t.Fatalf("untrusted remote must ignore XFF, got %q", got)
	}

	trustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	trustedReq.RemoteAddr = "10.0.0.2:1234"
	trustedReq.Header.Set("X-Forwarded-For", "198.51.100.7, 10.0.0.5")
	if got := ClientIP(trustedReq, trusted); got != "198.51.100.7" {
		t.Fatalf("trusted proxy should resolve client IP from right-to-left, got %q", got)
	}
}
