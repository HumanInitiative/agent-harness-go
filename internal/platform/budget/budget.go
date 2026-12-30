// Package budget tracks per-request execution limits (tool calls, model
// calls, agent nesting depth, and cumulative token usage) across agents and
// nested calls such as on-demand extraction.
package budget

import (
	"context"
	"errors"
	"sync"
)

var (
	// ErrToolCallBudget is returned when a request exceeds MaxToolCalls.
	ErrToolCallBudget = errors.New("budget: tool call limit exceeded")
	// ErrModelCallBudget is returned when a request exceeds MaxModelCalls.
	ErrModelCallBudget = errors.New("budget: model call limit exceeded")
	// ErrMaxDepth is returned when agent nesting exceeds MaxDepth.
	ErrMaxDepth = errors.New("budget: maximum agent nesting depth exceeded")
)

// Limits configures a Budget. Zero disables the corresponding cap.
type Limits struct {
	MaxToolCalls  int
	MaxModelCalls int
	MaxDepth      int
}

// Summary is a point-in-time snapshot of budget consumption.
type Summary struct {
	ToolCalls    int
	ModelCalls   int
	InputTokens  int
	OutputTokens int
	Depth        int
}

// Budget enforces per-request execution caps safely across concurrent goroutines.
type Budget struct {
	limits Limits

	mu           sync.Mutex
	toolCalls    int
	modelCalls   int
	inputTokens  int
	outputTokens int
	depth        int
}

// New builds a Budget with the given limits.
func New(limits Limits) *Budget {
	return &Budget{limits: limits}
}

type ctxKey struct{}

// WithBudget returns a copy of ctx carrying b.
func WithBudget(ctx context.Context, b *Budget) context.Context {
	return context.WithValue(ctx, ctxKey{}, b)
}

// FromContext returns the Budget attached to ctx, or nil if none exists.
func FromContext(ctx context.Context) *Budget {
	b, _ := ctx.Value(ctxKey{}).(*Budget)
	return b
}

// ConsumeToolCall records one tool invocation and fails if MaxToolCalls would be exceeded.
func (b *Budget) ConsumeToolCall() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limits.MaxToolCalls > 0 && b.toolCalls >= b.limits.MaxToolCalls {
		return ErrToolCallBudget
	}
	b.toolCalls++
	return nil
}

// ConsumeModelCall records one model call and fails if MaxModelCalls would be exceeded.
func (b *Budget) ConsumeModelCall() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limits.MaxModelCalls > 0 && b.modelCalls >= b.limits.MaxModelCalls {
		return ErrModelCallBudget
	}
	b.modelCalls++
	return nil
}

// EnterAgent increments the active nesting depth and returns a leave function.
func (b *Budget) EnterAgent() (func(), error) {
	if b == nil {
		return func() {}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limits.MaxDepth > 0 && b.depth >= b.limits.MaxDepth {
		return nil, ErrMaxDepth
	}
	b.depth++
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			b.depth--
			b.mu.Unlock()
		})
	}, nil
}

// AddUsage accumulates input and output token counts safely.
func (b *Budget) AddUsage(in, out int) {
	if b == nil || (in == 0 && out == 0) {
		return
	}
	b.mu.Lock()
	b.inputTokens += in
	b.outputTokens += out
	b.mu.Unlock()
}

// Snapshot returns a consistent copy of consumption counters.
func (b *Budget) Snapshot() Summary {
	if b == nil {
		return Summary{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return Summary{
		ToolCalls:    b.toolCalls,
		ModelCalls:   b.modelCalls,
		InputTokens:  b.inputTokens,
		OutputTokens: b.outputTokens,
		Depth:        b.depth,
	}
}
