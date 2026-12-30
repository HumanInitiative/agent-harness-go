package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
	"github.com/HumanInitiative/agent-harness-go/internal/platform/logger"
)

const apiKeyHeader = "X-API-Key"

// APIKeyAuth authenticates requests by a static API key in the X-API-Key
// header. Several keys can be active at once, which is what makes rotation
// possible without downtime: add the new key, move clients over, remove
// the old one.
type APIKeyAuth struct {
	keys        []apiKey
	failLimiter *IPRateLimiter
}

type apiKey struct {
	hash [sha256.Size]byte
	// id is a short fingerprint of the key. It is safe to log and to use as
	// a rate-limit bucket: it identifies which key was used without
	// revealing it.
	id     string
	scopes []string
}

// apiKeyIDFrom returns the fingerprint of the key that authenticated the
// request, or "" if the request did not pass through APIKeyAuth.
func apiKeyIDFrom(ctx context.Context) string {
	return caller.KeyID(ctx)
}

// KeyFingerprint returns the identifier the harness uses for an API key in
// logs and in CSR_REVIEWER_KEY_IDS: the first 12 hex digits of its SHA-256.
// It identifies a key without revealing it.
func KeyFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:12]
}

// NewAPIKeyAuth builds the middleware with default scopes (chat, reports,
// outreach). It refuses to build with no keys so the API can never start open.
func NewAPIKeyAuth(keys []string) (*APIKeyAuth, error) {
	return NewAPIKeyAuthWithScopes(keys, nil, nil)
}

// NewAPIKeyAuthWithScopes builds the middleware with per-key scopes keyed by
// KeyFingerprint. Keys absent from apiKeyScopes default to chat, reports, and
// outreach, plus csr:review when present in reviewerKeyIDs.
func NewAPIKeyAuthWithScopes(keys []string, apiKeyScopes map[string][]string, reviewerKeyIDs []string) (*APIKeyAuth, error) {
	if len(keys) == 0 {
		return nil, errors.New("httpapi: at least one API key is required")
	}
	reviewers := make(map[string]bool, len(reviewerKeyIDs))
	for _, id := range reviewerKeyIDs {
		if norm := strings.ToLower(strings.TrimSpace(id)); norm != "" {
			reviewers[norm] = true
		}
	}
	a := &APIKeyAuth{keys: make([]apiKey, 0, len(keys))}
	for _, k := range keys {
		sum := sha256.Sum256([]byte(k))
		id := KeyFingerprint(k)
		var scopes []string
		if explicit, ok := apiKeyScopes[id]; ok && len(explicit) > 0 {
			scopes = make([]string, 0, len(explicit))
			for _, s := range explicit {
				if norm := strings.TrimSpace(s); norm != "" && !slices.Contains(scopes, norm) {
					scopes = append(scopes, norm)
				}
			}
		} else {
			scopes = []string{caller.ScopeChat, caller.ScopeReports, caller.ScopeOutreach}
			if reviewers[id] {
				scopes = append(scopes, caller.ScopeCSRReview)
			}
		}
		a.keys = append(a.keys, apiKey{hash: sum, id: id, scopes: scopes})
	}
	return a, nil
}

// WithAuthFailureLimiter rate-limits repeated missing/invalid key attempts per IP.
func (a *APIKeyAuth) WithAuthFailureLimiter(lim *IPRateLimiter) *APIKeyAuth {
	a.failLimiter = lim
	return a
}

// Middleware rejects requests without a valid key with 401.
func (a *APIKeyAuth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		presented := r.Header.Get(apiKeyHeader)
		if presented == "" {
			a.rejectUnauthorized(w, r, "missing "+apiKeyHeader+" header")
			return
		}

		matched, ok := a.match(presented)
		if !ok {
			a.rejectUnauthorized(w, r, "invalid API key")
			return
		}

		ctx := caller.WithKeyID(r.Context(), matched.id)
		ctx = caller.WithScopes(ctx, matched.scopes)
		ctx = logger.WithAttrs(ctx, slog.String("api_key_id", matched.id))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *APIKeyAuth) rejectUnauthorized(w http.ResponseWriter, r *http.Request, msg string) {
	if a.failLimiter != nil {
		ip := caller.ClientIP(r.Context())
		if ip == "" {
			ip = remoteHost(r.RemoteAddr)
		}
		if ok, delay := a.failLimiter.Allow(ip); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(delay.Seconds()))))
			writeError(w, r, http.StatusTooManyRequests, codeRateLimited, "too many failed authentication attempts, retry later")
			return
		}
	}
	writeError(w, r, http.StatusUnauthorized, codeUnauthorized, msg)
}

// RequireScope returns middleware that allows only callers holding scope.
func RequireScope(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !caller.HasScope(r.Context(), scope) {
				writeError(w, r, http.StatusForbidden, codeForbidden, "API key lacks required scope")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// match compares hashes rather than raw keys, so every comparison has the
// same length, and uses a constant-time compare against every configured
// key without stopping early — how long a check takes reveals nothing about
// which key, or how much of one, was right.
func (a *APIKeyAuth) match(presented string) (apiKey, bool) {
	sum := sha256.Sum256([]byte(presented))
	var matched apiKey
	found := false
	for _, k := range a.keys {
		if subtle.ConstantTimeCompare(sum[:], k.hash[:]) == 1 {
			matched = k
			found = true
		}
	}
	return matched, found
}
