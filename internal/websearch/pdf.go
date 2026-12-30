package websearch

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
)

// PDFExtractor turns a PDF file into plain text, with pages separated by
// PageBreak.
type PDFExtractor interface {
	ExtractText(ctx context.Context, path string) (string, error)
}

// PageBreak separates the pages of a PDF in Page.Content. It is the form
// feed pdftotext writes after every page, kept so callers can work page by
// page (e.g. pick the few pages of a 300-page report that matter).
const PageBreak = "\f"

// PDFToText extracts text by running poppler's pdftotext. It is optional:
// when pdftotext is not installed, NewPDFToText reports ErrPDFUnavailable and
// the fetcher returns that error for PDFs instead of failing at startup.
// CSR and sustainability reports are mostly PDFs, so installing poppler-utils
// is recommended for the CSR discovery work.
type PDFToText struct {
	path      string
	timeout   time.Duration
	maxOutput int
}

// NewPDFToText locates pdftotext on PATH.
func NewPDFToText(timeout time.Duration, maxOutputBytes int) (*PDFToText, error) {
	path, err := exec.LookPath("pdftotext")
	if err != nil {
		return nil, fmt.Errorf("%w: pdftotext not found on PATH (install poppler-utils)", ErrPDFUnavailable)
	}
	return NewPDFToTextAt(path, timeout, maxOutputBytes), nil
}

// NewPDFToTextAt uses the pdftotext binary at path.
func NewPDFToTextAt(path string, timeout time.Duration, maxOutputBytes int) *PDFToText {
	return &PDFToText{path: path, timeout: timeout, maxOutput: maxOutputBytes}
}

// ExtractText implements PDFExtractor.
func (p *PDFToText) ExtractText(ctx context.Context, path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("websearch: pdftotext: resolve path: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, p.path, "-enc", "UTF-8", "-q", absPath, "-")
	// Never inherit process environment (GEMINI_API_KEY, API_KEYS, REDIS_URL, etc.)
	// when running pdftotext over untrusted PDFs.
	cmd.Env = []string{"LC_ALL=C.UTF-8", "LANG=C.UTF-8", "PATH=/usr/bin:/bin"}
	cmd.Stdin = nil
	cmd.Stdout = &limitedBuffer{buf: &out, max: p.maxOutput}
	cmd.Stderr = &limitedBuffer{buf: &stderr, max: 4 << 10}
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("websearch: pdftotext: %w", err)
	}
	return out.String(), nil
}

// limitedBuffer keeps at most max bytes and silently discards the rest, so a
// huge report cannot exhaust memory; the caller truncates further anyway.
type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}
