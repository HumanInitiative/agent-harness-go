package caller

import (
	"context"
	"testing"
)

func TestKeyID(t *testing.T) {
	if KeyID(context.Background()) != "" {
		t.Fatal("an unauthenticated context has no key")
	}
	if got := KeyID(WithKeyID(context.Background(), "a1b2c3d4e5f6")); got != "a1b2c3d4e5f6" {
		t.Fatalf("got %q", got)
	}
}

func TestScopesAndClientIP(t *testing.T) {
	ctx := context.Background()
	if !HasScope(ctx, "") || HasScope(ctx, ScopeChat) || Scopes(ctx) != nil {
		t.Fatal("empty context should have no scopes")
	}
	orig := []string{ScopeChat, ScopeReports}
	ctx = WithScopes(ctx, orig)
	orig[0] = ScopeAll // must not mutate stored copy
	if !HasScope(ctx, ScopeChat) || !HasScope(ctx, ScopeReports) || HasScope(ctx, ScopeCSRReview) {
		t.Fatalf("unexpected scopes: %v", Scopes(ctx))
	}
	got := Scopes(ctx)
	got[0] = ScopeAll
	if HasScope(ctx, ScopeCSRReview) {
		t.Fatal("Scopes must return a defensive copy")
	}
	if !HasScope(WithScopes(context.Background(), []string{ScopeAll}), ScopeCSRReview) {
		t.Fatal("wildcard scope must satisfy any scope")
	}
	if ClientIP(ctx) != "" || ClientIP(WithClientIP(ctx, "203.0.113.7")) != "203.0.113.7" {
		t.Fatal("unexpected client IP handling")
	}
}
