package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/HumanInitiative/agent-harness-go/internal/application/prospecting"
	"github.com/HumanInitiative/agent-harness-go/internal/domain/outreach"
	"github.com/HumanInitiative/agent-harness-go/internal/ports/outbound"
)

const (
	defaultShortlistToolLimit  = 5
	maxShortlistToolLimit      = 5
	maxShortlistToolEmailLimit = 3
)

// ProspectRunner is the part of prospecting.Service needed by ShortlistFundersTool.
type ProspectRunner interface {
	Run(ctx context.Context, in prospecting.Input) (outreach.Shortlist, error)
}

// ShortlistFundersTool ranks companies from the local CSR index against a
// Human Initiative program and optionally drafts approach emails.
type ShortlistFundersTool struct {
	runner ProspectRunner
}

// NewShortlistFundersTool builds the tool over a ProspectRunner.
func NewShortlistFundersTool(runner ProspectRunner) *ShortlistFundersTool {
	return &ShortlistFundersTool{runner: runner}
}

func (t *ShortlistFundersTool) Name() string { return "shortlist_funders" }

func (t *ShortlistFundersTool) Description() string {
	return "Shortlists companies from the local CSR index that match a Human Initiative program (by program_id or " +
		"inline program criteria). Limit is capped at 5 (or 3 when emails=true). Emails default to false to keep " +
		"calls fast and low-cost."
}

func (t *ShortlistFundersTool) InputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"program_id": map[string]any{"type": "string", "description": "Catalog program ID. Provide this or program, not both."},
			"program": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":          map[string]any{"type": "string"},
					"description":   map[string]any{"type": "string"},
					"focus_areas":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"regions":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"program_types": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"limit":  map[string]any{"type": "integer", "description": "Maximum companies to return (1-5; capped at 3 when emails=true)."},
			"emails": map[string]any{"type": "boolean", "description": "Draft approach emails for each shortlisted company. Defaults to false."},
		},
	}
}

func (t *ShortlistFundersTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ProgramID string `json:"program_id"`
		Program   *struct {
			Name         string   `json:"name"`
			Description  string   `json:"description"`
			FocusAreas   []string `json:"focus_areas"`
			Regions      []string `json:"regions"`
			ProgramTypes []string `json:"program_types"`
		} `json:"program"`
		Limit  int  `json:"limit"`
		Emails bool `json:"emails"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("shortlist_funders: invalid arguments: %w", err)
	}
	maxLimit := maxShortlistToolLimit
	if in.Emails {
		maxLimit = maxShortlistToolEmailLimit
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultShortlistToolLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	req := prospecting.Input{
		ProgramID: in.ProgramID,
		Limit:     limit,
		Emails:    in.Emails,
	}
	if in.Program != nil {
		req.Program = outreach.Program{
			Name:         in.Program.Name,
			Description:  in.Program.Description,
			FocusAreas:   in.Program.FocusAreas,
			Regions:      in.Program.Regions,
			ProgramTypes: in.Program.ProgramTypes,
		}
	}

	list, err := t.runner.Run(ctx, req)
	if err != nil {
		switch {
		case errors.Is(err, prospecting.ErrInvalidInput):
			return "", fmt.Errorf("shortlist_funders: %w", err)
		case errors.Is(err, outbound.ErrProgramNotFound):
			return "", fmt.Errorf("shortlist_funders: no program with id %q", in.ProgramID)
		case errors.Is(err, prospecting.ErrNoProspects):
			return "", fmt.Errorf("shortlist_funders: %w", err)
		default:
			return "", errors.New("shortlist_funders: prospect shortlisting is temporarily unavailable")
		}
	}

	type emailSummary struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	type entrySummary struct {
		CompanyID       int64         `json:"company_id"`
		Name            string        `json:"name"`
		Verified        bool          `json:"verified"`
		Score           int           `json:"score"`
		Reasons         []string      `json:"reasons"`
		ProposalChannel string        `json:"proposal_channel,omitempty"`
		Notes           []string      `json:"notes"`
		Email           *emailSummary `json:"email,omitempty"`
	}
	entries := make([]entrySummary, 0, len(list.Entries))
	for _, e := range list.Entries {
		notes := e.Notes
		if notes == nil {
			notes = []string{}
		}
		item := entrySummary{
			CompanyID:       e.Candidate.CompanyID,
			Name:            e.Candidate.Name,
			Verified:        e.Candidate.Verified,
			Score:           e.Candidate.Score,
			Reasons:         e.Candidate.Reasons,
			ProposalChannel: e.Candidate.ProposalChannel,
			Notes:           notes,
		}
		if e.Email != nil {
			item.Email = &emailSummary{Subject: e.Email.Subject, Body: e.Email.Body}
		}
		entries = append(entries, item)
	}
	warnings := list.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	b, err := json.Marshal(struct {
		Program  string         `json:"program"`
		Warnings []string       `json:"warnings"`
		Entries  []entrySummary `json:"entries"`
	}{
		Program:  list.Program.Name,
		Warnings: warnings,
		Entries:  entries,
	})
	if err != nil {
		return "", errors.New("shortlist_funders: could not encode shortlist")
	}
	return string(b), nil
}
