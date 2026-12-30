// Package httpapi is the harness's inbound HTTP adapter: it turns
// JSON-over-HTTP requests into calls against internal/application/agent and
// results back into JSON responses. It contains no business logic, so the
// same use case could be driven by another transport (a CLI, a queue
// consumer) without changing internal/application.
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
)

// RouterConfig holds the transport-level settings of the HTTP API.
type RouterConfig struct {
	// RequestTimeout bounds one /api/v1 request, model call included.
	RequestTimeout time.Duration
	// MaxRequestBytes caps the size of a request body.
	MaxRequestBytes int64
	// SwaggerEnabled mounts the Swagger UI at /swagger/. Disable it in
	// production unless the API documentation is meant to be public.
	SwaggerEnabled bool
	// APIKeys are the accepted X-API-Key values. At least one is required.
	APIKeys []string
	// APIKeyScopes optionally maps KeyFingerprint -> explicit scopes.
	APIKeyScopes map[string][]string
	// ReviewerKeyIDs lists key fingerprints granted csr:review when absent
	// from APIKeyScopes.
	ReviewerKeyIDs []string
	// TrustedProxyCIDRs lists reverse-proxy CIDRs allowed to set X-Forwarded-For.
	TrustedProxyCIDRs []string
	// RateLimitPerMinute and RateLimitBurst configure the per-key limit.
	RateLimitPerMinute int
	RateLimitBurst     int
	// UnauthRateLimitPerMinute and UnauthRateLimitBurst limit auth failures
	// and public routes per IP. Zero values default to 60 and 20.
	UnauthRateLimitPerMinute int
	UnauthRateLimitBurst     int
	// Reports serves POST /api/v1/reports, GET /api/v1/programs and the
	// page at /reports. Nil leaves them unmounted (404), which is how the
	// report feature stays off.
	Reports *ReportHandler
	// Outreach serves POST /api/v1/outreach (the pilot 2 shortlist). Nil
	// leaves it unmounted (404).
	Outreach *OutreachHandler
	// CSRReview serves human-review endpoints for the CSR index. Nil leaves
	// them unmounted (404).
	CSRReview *CSRReviewHandler
}

// NewRouter builds the complete HTTP router.
//
// Middleware order, outermost first:
//
//	RequestID -> AttachClientIP -> SecurityHeaders -> RequestLogging -> Recover   (every route)
//	NoStore -> LimitBody -> APIKeyAuth -> RateLimiter -> Timeout                  (/api/v1 only)
func NewRouter(chat *ChatHandler, log *slog.Logger, cfg RouterConfig) (http.Handler, error) {
	if cfg.RequestTimeout <= 0 {
		return nil, errors.New("httpapi: RequestTimeout must be positive")
	}
	if cfg.MaxRequestBytes <= 0 {
		return nil, errors.New("httpapi: MaxRequestBytes must be positive")
	}
	trustedProxies, err := ParseTrustedProxies(cfg.TrustedProxyCIDRs)
	if err != nil {
		return nil, err
	}
	unauthPerMin := cfg.UnauthRateLimitPerMinute
	if unauthPerMin == 0 {
		unauthPerMin = 60
	}
	unauthBurst := cfg.UnauthRateLimitBurst
	if unauthBurst == 0 {
		unauthBurst = 20
	}
	ipLimiter, err := NewIPRateLimiter(unauthPerMin, unauthBurst)
	if err != nil {
		return nil, err
	}
	auth, err := NewAPIKeyAuthWithScopes(cfg.APIKeys, cfg.APIKeyScopes, cfg.ReviewerKeyIDs)
	if err != nil {
		return nil, err
	}
	auth.WithAuthFailureLimiter(ipLimiter)
	limiter, err := NewRateLimiter(cfg.RateLimitPerMinute, cfg.RateLimitBurst)
	if err != nil {
		return nil, err
	}

	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(AttachClientIP(trustedProxies))
	r.Use(SecurityHeaders)
	r.Use(RequestLogging(log))
	r.Use(Recover(log))

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, codeNotFound, "no such endpoint")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "method not allowed for this endpoint")
	})

	r.Get("/healthz", Healthz)
	r.Get("/readyz", Readyz)

	r.Route("/api/v1", func(api chi.Router) {
		api.Use(NoStore)
		api.Use(LimitBody(cfg.MaxRequestBytes))
		api.Use(auth.Middleware)
		api.Use(limiter.Middleware)
		api.Use(Timeout(cfg.RequestTimeout))
		api.With(RequireScope(caller.ScopeChat)).Method(http.MethodPost, "/chat", chat)
		if cfg.Outreach != nil {
			outreachScope := RequireScope(caller.ScopeOutreach)
			api.With(outreachScope).Method(http.MethodPost, "/outreach", cfg.Outreach)
			api.With(outreachScope).Get("/outreach/programs", cfg.Outreach.Catalog)
			api.With(outreachScope).Get("/outreach/vocabulary", cfg.Outreach.Vocabulary)
			api.With(outreachScope).Get("/outreach/jobs/{id}", cfg.Outreach.JobStatus)
		}
		if cfg.Reports != nil {
			reportsScope := RequireScope(caller.ScopeReports)
			api.With(reportsScope).Method(http.MethodPost, "/reports", cfg.Reports)
			api.With(reportsScope).Get("/programs", cfg.Reports.Programs)
		}
		if cfg.CSRReview != nil {
			reviewScope := RequireScope(caller.ScopeCSRReview)
			api.With(reviewScope).Get("/csr/companies/new", cfg.CSRReview.ListNew)
			api.With(reviewScope).Patch("/csr/companies/{id}/status", cfg.CSRReview.SetStatus)
		}
	})

	if cfg.Reports != nil {
		// The page itself is static and public; the API calls it makes are not.
		page := ReportPage()
		r.With(ipLimiter.Middleware).Get("/reports", page.ServeHTTP)
		r.With(ipLimiter.Middleware).Get("/reports/{asset}", page.ServeHTTP)
	}

	if cfg.SwaggerEnabled {
		// Generated from the @-annotations by `make swagger`.
		r.With(ipLimiter.Middleware).Get("/swagger/*", httpSwagger.WrapHandler)
	}

	return r, nil
}
