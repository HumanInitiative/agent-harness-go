package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/HumanInitiative/agent-harness-go/internal/application/prospecting"
	"github.com/HumanInitiative/agent-harness-go/internal/domain/outreach"
	"github.com/HumanInitiative/agent-harness-go/internal/ports/outbound"
)

type fakeProspectRunner struct {
	list outreach.Shortlist
	err  error
	got  prospecting.Input
}

func (f *fakeProspectRunner) Run(_ context.Context, in prospecting.Input) (outreach.Shortlist, error) {
	f.got = in
	return f.list, f.err
}

var _ outbound.ToolHandler = (*ShortlistFundersTool)(nil)

func TestShortlistFundersTool_CapsLimitsAndSanitizesErrors(t *testing.T) {
	r := &fakeProspectRunner{list: outreach.Shortlist{
		Program: outreach.Program{Name: "Beasiswa"},
		Entries: []outreach.Entry{{Candidate: outreach.Candidate{CompanyID: 1, Name: "PT A", Score: 80}}},
	}}
	tool := NewShortlistFundersTool(r)

	out, err := tool.Execute(context.Background(), json.RawMessage(`{"program_id":"p1","limit":20}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if r.got.Limit != 5 || r.got.Emails {
		t.Fatalf("expected limit capped at 5 and emails=false, got %+v", r.got)
	}
	if !strings.Contains(out, "PT A") {
		t.Fatalf("unexpected output: %s", out)
	}

	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"program_id":"p1","limit":10,"emails":true}`)); err != nil {
		t.Fatalf("Execute with emails: %v", err)
	}
	if r.got.Limit != 3 || !r.got.Emails {
		t.Fatalf("expected limit capped at 3 when emails=true, got %+v", r.got)
	}

	if _, err := NewShortlistFundersTool(&fakeProspectRunner{err: errors.New("sqlite secret")}).Execute(context.Background(), json.RawMessage(`{"program_id":"p1"}`)); err == nil || strings.Contains(err.Error(), "sqlite secret") {
		t.Fatalf("expected sanitized error, got %v", err)
	}
}
