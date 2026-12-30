package budget

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestBudget_EnforcesLimitsAndTracksUsage(t *testing.T) {
	b := New(Limits{MaxToolCalls: 2, MaxModelCalls: 2, MaxDepth: 1})
	ctx := WithBudget(context.Background(), b)
	if FromContext(ctx) != b {
		t.Fatal("budget missing from context")
	}

	if err := b.ConsumeToolCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ConsumeToolCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ConsumeToolCall(); !errors.Is(err, ErrToolCallBudget) {
		t.Fatalf("expected ErrToolCallBudget, got %v", err)
	}

	if err := b.ConsumeModelCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ConsumeModelCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ConsumeModelCall(); !errors.Is(err, ErrModelCallBudget) {
		t.Fatalf("expected ErrModelCallBudget, got %v", err)
	}

	leave, err := b.EnterAgent()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.EnterAgent(); !errors.Is(err, ErrMaxDepth) {
		t.Fatalf("expected ErrMaxDepth, got %v", err)
	}
	leave()
	leave() // idempotent
	if s := b.Snapshot(); s.Depth != 0 {
		t.Fatalf("depth = %d, want 0", s.Depth)
	}

	b.AddUsage(100, 40)
	b.AddUsage(50, 20)
	s := b.Snapshot()
	if s.ToolCalls != 2 || s.ModelCalls != 2 || s.InputTokens != 150 || s.OutputTokens != 60 {
		t.Fatalf("unexpected snapshot: %+v", s)
	}
}

func TestBudget_NilSafeAndConcurrent(t *testing.T) {
	var b *Budget
	if err := b.ConsumeToolCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ConsumeModelCall(); err != nil {
		t.Fatal(err)
	}
	leave, err := b.EnterAgent()
	if err != nil {
		t.Fatal(err)
	}
	leave()
	b.AddUsage(10, 5)
	if s := b.Snapshot(); s != (Summary{}) {
		t.Fatalf("unexpected nil snapshot: %+v", s)
	}

	live := New(Limits{MaxToolCalls: 100})
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				_ = live.ConsumeToolCall()
				live.AddUsage(1, 2)
			}
		}()
	}
	wg.Wait()
	s := live.Snapshot()
	if s.ToolCalls != 100 || s.InputTokens != 100 || s.OutputTokens != 200 {
		t.Fatalf("unexpected concurrent snapshot: %+v", s)
	}
}
