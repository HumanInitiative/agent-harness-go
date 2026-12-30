package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/HumanInitiative/agent-harness-go/internal/application/reporting"
	"github.com/HumanInitiative/agent-harness-go/internal/domain/report"
	"github.com/HumanInitiative/agent-harness-go/internal/ports/outbound"
)

// ReportDrafter is the part of reporting.Service needed by DraftDonationReportTool.
type ReportDrafter interface {
	Generate(ctx context.Context, in reporting.Input) (report.Draft, error)
}

// DraftDonationReportTool builds a grounded donation report draft from the
// configured donation figures and activity documents.
type DraftDonationReportTool struct {
	drafter ReportDrafter
}

// NewDraftDonationReportTool builds the tool over a ReportDrafter.
func NewDraftDonationReportTool(drafter ReportDrafter) *DraftDonationReportTool {
	return &DraftDonationReportTool{drafter: drafter}
}

func (t *DraftDonationReportTool) Name() string { return "draft_donation_report" }

func (t *DraftDonationReportTool) Description() string {
	return "Drafts a donation report (Markdown) for one program and date range using verified donation figures and " +
		"activity documents. Returns markdown, reviewer notes, and cited sources. Dates are YYYY-MM-DD."
}

func (t *DraftDonationReportTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"program_id": map[string]any{"type": "string", "description": "Program identifier."},
			"from":       map[string]any{"type": "string", "description": "First day of the period, YYYY-MM-DD."},
			"to":         map[string]any{"type": "string", "description": "Last day of the period, YYYY-MM-DD."},
			"documents":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional subset of plain file names."},
		},
		"required": []string{"program_id", "from", "to"},
	}
}

func (t *DraftDonationReportTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ProgramID string   `json:"program_id"`
		From      string   `json:"from"`
		To        string   `json:"to"`
		Documents []string `json:"documents"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("draft_donation_report: invalid arguments: %w", err)
	}
	from, err := time.Parse(dateLayout, in.From)
	if err != nil {
		return "", errors.New("draft_donation_report: from must be YYYY-MM-DD")
	}
	to, err := time.Parse(dateLayout, in.To)
	if err != nil {
		return "", errors.New("draft_donation_report: to must be YYYY-MM-DD")
	}
	draft, err := t.drafter.Generate(ctx, reporting.Input{
		ProgramID: in.ProgramID,
		From:      from,
		To:        to,
		Documents: in.Documents,
	})
	if err != nil {
		switch {
		case errors.Is(err, reporting.ErrInvalidInput):
			return "", fmt.Errorf("draft_donation_report: %w", err)
		case errors.Is(err, outbound.ErrProgramNotFound):
			return "", fmt.Errorf("draft_donation_report: no program with id %q", in.ProgramID)
		case errors.Is(err, outbound.ErrDocumentNotFound):
			return "", errors.New("draft_donation_report: requested activity document was not found")
		case errors.Is(err, reporting.ErrNoDocuments):
			return "", errors.New("draft_donation_report: no activity documents are available for this program")
		case errors.Is(err, reporting.ErrNarrativeRejected):
			return "", errors.New("draft_donation_report: could not produce a verified narrative; try again")
		default:
			return "", errors.New("draft_donation_report: report drafting is temporarily unavailable")
		}
	}
	notes := draft.Notes
	if notes == nil {
		notes = []string{}
	}
	sources := draft.Sources
	if sources == nil {
		sources = []string{}
	}
	b, err := json.Marshal(struct {
		Markdown string   `json:"markdown"`
		Notes    []string `json:"notes"`
		Sources  []string `json:"sources"`
	}{
		Markdown: draft.Markdown(),
		Notes:    notes,
		Sources:  sources,
	})
	if err != nil {
		return "", errors.New("draft_donation_report: could not encode draft")
	}
	return string(b), nil
}
