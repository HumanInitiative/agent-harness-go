package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
	"github.com/HumanInitiative/agent-harness-go/internal/websearch/csr"
)

// CSRReviewStore is the subset of csr.Store used by CSRReviewHandler.
type CSRReviewStore interface {
	NewCompanies(ctx context.Context, limit int) ([]csr.SignalSummary, error)
	Company(ctx context.Context, id int64) (csr.Company, error)
	SetStatus(ctx context.Context, companyID int64, status string) error
}

// CSRReviewHandler provides authenticated, audited human-review endpoints for
// the CSR company index.
type CSRReviewHandler struct {
	store  CSRReviewStore
	logger *slog.Logger
}

// NewCSRReviewHandler builds a CSRReviewHandler.
func NewCSRReviewHandler(store CSRReviewStore, logger *slog.Logger) *CSRReviewHandler {
	return &CSRReviewHandler{store: store, logger: logger}
}

// ListNew handles GET /api/v1/csr/companies/new.
//
//	@Summary	List CSR companies awaiting human review
//	@Tags		csr-review
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		limit	query		int	false	"Maximum companies to return (1-100, default 20)"
//	@Success	200		{array}		CSRCompanyReviewDTO
//	@Failure	401		{object}	ErrorResponse	"unauthorized"
//	@Failure	403		{object}	ErrorResponse	"forbidden: missing csr:review scope"
//	@Failure	429		{object}	ErrorResponse	"rate_limited"
//	@Failure	500		{object}	ErrorResponse	"internal_error"
//	@Router		/api/v1/csr/companies/new [get]
func (h *CSRReviewHandler) ListNew(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			writeError(w, r, http.StatusBadRequest, codeInvalidRequest, "limit must be an integer between 1 and 100")
			return
		}
		limit = n
	}
	list, err := h.store.NewCompanies(r.Context(), limit)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list new CSR companies failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, codeInternal, "internal server error")
		return
	}
	out := make([]CSRCompanyReviewDTO, 0, len(list))
	for _, s := range list {
		c := s.Company
		out = append(out, CSRCompanyReviewDTO{
			ID:           c.ID,
			Name:         c.Name,
			Source:       c.Source,
			Domain:       c.Domain,
			DomainStatus: c.DomainStatus,
			Status:       c.Status,
			ReviewNote:   c.ReviewNote,
			Hosts:        s.Hosts,
			Signals:      s.Signals,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// SetStatus handles PATCH /api/v1/csr/companies/{id}/status.
//
//	@Summary	Update a CSR company's human review status
//	@Tags		csr-review
//	@Accept		json
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		id		path		int						true	"Company ID"
//	@Param		request	body		CSRStatusUpdateRequest	true	"New status"
//	@Success	200		{object}	CSRCompanyStatusDTO
//	@Failure	400		{object}	ErrorResponse	"invalid_request"
//	@Failure	401		{object}	ErrorResponse	"unauthorized"
//	@Failure	403		{object}	ErrorResponse	"forbidden: missing csr:review scope"
//	@Failure	404		{object}	ErrorResponse	"not_found"
//	@Failure	429		{object}	ErrorResponse	"rate_limited"
//	@Failure	500		{object}	ErrorResponse	"internal_error"
//	@Router		/api/v1/csr/companies/{id}/status [patch]
func (h *CSRReviewHandler) SetStatus(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, r, http.StatusBadRequest, codeInvalidRequest, "company id must be a positive integer")
		return
	}
	var req CSRStatusUpdateRequest
	if !decodeJSON(w, r, &req, `{"status": "verified"}`) {
		return
	}
	switch req.Status {
	case csr.StatusVerified, csr.StatusExcluded, csr.StatusNew:
	default:
		writeError(w, r, http.StatusBadRequest, codeInvalidRequest, "status must be one of: new, verified, excluded")
		return
	}

	company, err := h.store.Company(r.Context(), id)
	if errors.Is(err, csr.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, codeNotFound, "no company with that id")
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "load CSR company failed", "company_id", id, "error", err)
		writeError(w, r, http.StatusInternalServerError, codeInternal, "internal server error")
		return
	}
	if err := h.store.SetStatus(r.Context(), id, req.Status); err != nil {
		h.logger.ErrorContext(r.Context(), "update CSR company status failed", "company_id", id, "error", err)
		writeError(w, r, http.StatusInternalServerError, codeInternal, "internal server error")
		return
	}

	h.logger.InfoContext(r.Context(), "csr company status changed via api",
		"company_id", company.ID,
		"company", company.Name,
		"from", company.Status,
		"to", req.Status,
		"reviewer_key_id", caller.KeyID(r.Context()),
		"client_ip", caller.ClientIP(r.Context()),
	)
	writeJSON(w, http.StatusOK, CSRCompanyStatusDTO{
		ID:             company.ID,
		Name:           company.Name,
		PreviousStatus: company.Status,
		Status:         req.Status,
	})
}
