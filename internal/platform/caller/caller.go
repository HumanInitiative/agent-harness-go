// Package caller carries who made a request through a context, so code
// far from the HTTP layer (a tool, for instance) can authorize an action
// without importing the adapter that authenticated the caller.
package caller

import "context"

// Scope constants for API key authorization.
const (
	ScopeChat      = "chat"
	ScopeReports   = "reports"
	ScopeOutreach  = "outreach"
	ScopeCSRReview = "csr:review"
	ScopeAll       = "*"
)

type keyIDKey struct{}
type scopesKey struct{}
type clientIPKey struct{}

// WithKeyID records the fingerprint of the API key that authenticated the
// request.
func WithKeyID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keyIDKey{}, id)
}

// KeyID returns the fingerprint of the API key that authenticated the
// request, or "" when the request was not authenticated by one.
func KeyID(ctx context.Context) string {
	id, _ := ctx.Value(keyIDKey{}).(string)
	return id
}

// WithScopes records the authorization scopes granted to the caller.
func WithScopes(ctx context.Context, scopes []string) context.Context {
	cp := append([]string(nil), scopes...)
	return context.WithValue(ctx, scopesKey{}, cp)
}

// Scopes returns a copy of the caller's scopes, or nil if none are attached.
func Scopes(ctx context.Context) []string {
	scopes, _ := ctx.Value(scopesKey{}).([]string)
	if len(scopes) == 0 {
		return nil
	}
	return append([]string(nil), scopes...)
}

// HasScope reports whether the caller holds scope (or ScopeAll "*").
func HasScope(ctx context.Context, scope string) bool {
	if scope == "" {
		return true
	}
	scopes, _ := ctx.Value(scopesKey{}).([]string)
	for _, s := range scopes {
		if s == ScopeAll || s == scope {
			return true
		}
	}
	return false
}

// WithClientIP records the verified client IP address for audit logging.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, ip)
}

// ClientIP returns the client IP attached to ctx, or "".
func ClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	return ip
}
