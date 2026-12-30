package outreach

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/HumanInitiative/agent-harness-go/internal/domain/report"
)

const maxEmailChars = 3000

var (
	emailAddress = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	webAddress   = regexp.MustCompile(`https?://[^\s)>\]"']+`)
	bareWWW      = regexp.MustCompile(`(?i)\bwww\.[a-z0-9.-]+\.[a-z]{2,}(?:/[^\s)>\]"']*)?`)
)

func normalizeURLToken(raw string) string {
	s := strings.ToLower(strings.TrimRight(raw, ".,;:)"))
	return strings.TrimRight(s, "/")
}

// VerifyEmail checks a drafted email against the candidate's evidence and
// the program it asks for. Problems are what make the email unusable (the
// model is asked again); notes are things a person should look at in an
// otherwise usable email.
func VerifyEmail(e Email, c Candidate, p Program) (problems, notes []string) {
	if strings.TrimSpace(e.Subject) == "" {
		problems = append(problems, "the subject is empty")
	}
	if strings.TrimSpace(e.Body) == "" {
		problems = append(problems, "the body is empty")
	}
	if len([]rune(e.Body)) > maxEmailChars {
		problems = append(problems, fmt.Sprintf("the body is longer than %d characters; keep it short", maxEmailChars))
	}
	if len(e.Cited) == 0 {
		problems = append(problems, "no evidence is cited: cite the evidence ids every claim about the company rests on")
	}
	var corpus strings.Builder
	corpus.WriteString(p.Name + " " + p.Description + " " + c.ProposalChannel + " " + c.Domain + " " + c.Name + " ")
	for _, id := range e.Cited {
		ev, ok := c.EvidenceByID(id)
		if !ok {
			problems = append(problems, fmt.Sprintf("evidence %d is not one of the evidence given for this company", id))
			continue
		}
		corpus.WriteString(ev.Title + " " + ev.Excerpt + " " + ev.URL + " ")
	}
	// The email is asked to say when the information is from, so the dates
	// of the evidence and of the last confirmation are legitimate numbers.
	for _, ev := range c.Evidence {
		corpus.WriteString(ev.Date.Format("2006-01-02") + " ")
	}
	corpus.WriteString(c.ConfirmedAt.Format("2006-01-02") + " ")
	for _, prog := range c.Programs {
		corpus.WriteString(prog.Name + " " + prog.PeriodStart + " " + prog.PeriodEnd + " " + prog.ProposalDeadline + " ")
	}

	// Compare contact addresses and links by exact normalized token sets rather
	// than substring checks, so "sr@example.co" cannot pass via
	// "csr@example.co.id" and invented "www." domains are caught.
	corpusStr := corpus.String()
	knownEmails := map[string]bool{}
	for _, em := range emailAddress.FindAllString(corpusStr, -1) {
		knownEmails[strings.ToLower(em)] = true
	}
	knownURLs := map[string]bool{}
	knownHosts := map[string]bool{}
	if d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Domain)), "www."); d != "" {
		knownHosts[d] = true
		knownHosts["www."+d] = true
	}
	for _, u := range webAddress.FindAllString(corpusStr, -1) {
		norm := normalizeURLToken(u)
		knownURLs[norm] = true
		if host := hostFromURLToken(norm); host != "" {
			knownHosts[host] = true
		}
	}
	for _, w := range bareWWW.FindAllString(corpusStr, -1) {
		norm := normalizeURLToken(w)
		knownURLs[norm] = true
		knownURLs["https://"+norm] = true
		knownURLs["http://"+norm] = true
	}

	draft := e.Subject + " " + e.Body
	for _, found := range emailAddress.FindAllString(draft, -1) {
		if !knownEmails[strings.ToLower(found)] {
			problems = append(problems, fmt.Sprintf("%q appears in no evidence or program text; never invent contact details", found))
		}
	}
	for _, found := range webAddress.FindAllString(draft, -1) {
		if !knownURLs[normalizeURLToken(found)] {
			problems = append(problems, fmt.Sprintf("%q appears in no evidence or program text; never invent contact details", found))
		}
	}
	for _, idx := range bareWWW.FindAllStringIndex(draft, -1) {
		// Skip occurrences that are part of an already-checked http(s):// URL.
		if idx[0] >= 3 && draft[idx[0]-3:idx[0]] == "://" {
			continue
		}
		norm := normalizeURLToken(draft[idx[0]:idx[1]])
		host := strings.SplitN(norm, "/", 2)[0]
		if !knownURLs[norm] && !knownURLs["https://"+norm] && !knownURLs["http://"+norm] && !knownHosts[host] {
			problems = append(problems, fmt.Sprintf("%q appears in no evidence or program text; never invent contact details", draft[idx[0]:idx[1]]))
		}
	}

	if bad := report.UnsupportedNumbers(draft, report.NumbersIn(corpusStr)); len(bad) > 0 {
		notes = append(notes, "Angka di email ini tidak ada di bukti yang dikutip maupun di data program: "+
			strings.Join(bad, ", ")+". Periksa sebelum dikirim.")
	}
	return problems, notes
}

func hostFromURLToken(norm string) string {
	rest := norm
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	return rest
}
