package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/HumanInitiative/agent-harness-go/internal/adapters/inbound/httpapi"
	"github.com/HumanInitiative/agent-harness-go/internal/websearch/csr"
)

func TestCSRReviewEndpoints_ScopeAndAudit(t *testing.T) {
	ctx := context.Background()
	store, err := csr.OpenStore(ctx, ":memory:", func() time.Time { return outreachDay })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	id, _, err := store.UpsertCompany(ctx, csr.Company{Name: "PT Review Me", Source: csr.SourceSignal})
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Fatalf("invalid id %d", id)
	}

	s := newTestServer(t, replyWith("unused"), func(cfg *httpapi.RouterConfig) {
		cfg.ReviewerKeyIDs = []string{httpapi.KeyFingerprint(testKey)}
		cfg.CSRReview = httpapi.NewCSRReviewHandler(store, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	})

	// Non-reviewer key is forbidden.
	expectError(t, s.do(http.MethodGet, "/api/v1/csr/companies/new", otherTestKey, ""), http.StatusForbidden, "forbidden")
	expectError(t, s.do(http.MethodPatch, "/api/v1/csr/companies/1/status", otherTestKey, `{"status":"verified"}`), http.StatusForbidden, "forbidden")

	// Reviewer key can list and update status.
	rec := s.do(http.MethodGet, "/api/v1/csr/companies/new", testKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list new status %d: %s", rec.Code, rec.Body.String())
	}
	var list []httpapi.CSRCompanyReviewDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].Name != "PT Review Me" {
		t.Fatalf("unexpected list: %v %+v", err, list)
	}

	patch := s.do(http.MethodPatch, "/api/v1/csr/companies/1/status", testKey, `{"status":"verified"}`)
	if patch.Code != http.StatusOK {
		t.Fatalf("patch status %d: %s", patch.Code, patch.Body.String())
	}
	var updated httpapi.CSRCompanyStatusDTO
	if err := json.Unmarshal(patch.Body.Bytes(), &updated); err != nil || updated.PreviousStatus != "new" || updated.Status != "verified" {
		t.Fatalf("unexpected updated DTO: %v %+v", err, updated)
	}
	if c, _ := store.Company(ctx, id); c.Status != csr.StatusVerified {
		t.Fatalf("status not persisted: %s", c.Status)
	}
	expectError(t, s.do(http.MethodPatch, "/api/v1/csr/companies/1/status", testKey, `{"status":"invalid"}`), http.StatusBadRequest, "invalid_request")
	expectError(t, s.do(http.MethodPatch, "/api/v1/csr/companies/999/status", testKey, `{"status":"verified"}`), http.StatusNotFound, "not_found")
}
