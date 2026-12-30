package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/HumanInitiative/agent-harness-go/internal/application/reporting"
	"github.com/HumanInitiative/agent-harness-go/internal/domain/report"
	"github.com/HumanInitiative/agent-harness-go/internal/ports/outbound"
)

type fakeDrafter struct {
	draft report.Draft
	err   error
	got   reporting.Input
}

func (f *fakeDrafter) Generate(_ context.Context, in reporting.Input) (report.Draft, error) {
	f.got = in
	return f.draft, f.err
}

var _ outbound.ToolHandler = (*DraftDonationReportTool)(nil)

func TestDraftDonationReportTool(t *testing.T) {
	fig := report.Figures{
		Program: report.Program{ID: "p1", Name: "Pangan"},
		Period:  report.Period{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)},
		AsOf:    fixedNow(),
	}
	draft, err := report.Assemble(fig, []report.Narrative{
		{Section: report.SectionActivities, Text: "100 paket.", Sources: []string{"lap.pdf"}},
		{Section: report.SectionChallenges, Text: "Lancar.", Sources: []string{"lap.pdf"}},
	}, []string{"cek"})
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDrafter{draft: draft}
	out, err := NewDraftDonationReportTool(d).Execute(context.Background(), json.RawMessage(`{"program_id":"p1","from":"2026-01-01","to":"2026-03-31"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, `"markdown"`) || !strings.Contains(out, "100 paket.") || !strings.Contains(out, `"notes":["cek"]`) {
		t.Fatalf("unexpected output: %s", out)
	}
	if _, err := NewDraftDonationReportTool(&fakeDrafter{err: errors.New("secret-db-path")}).Execute(context.Background(), json.RawMessage(`{"program_id":"p1","from":"2026-01-01","to":"2026-03-31"}`)); err == nil || strings.Contains(err.Error(), "secret-db-path") {
		t.Fatalf("expected sanitized error, got %v", err)
	}
}
