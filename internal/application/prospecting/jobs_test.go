package prospecting_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/HumanInitiative/agent-harness-go/internal/application/prospecting"
	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
)

func TestJobManager_SubmitPollAndCallerIsolation(t *testing.T) {
	src := prospects(candidate("PT A"))
	model := newModel(func(string, int) (string, error) {
		return `{"subject":"Kemitraan","body":"Halo tim CSR","cited_evidence":[1]}`, nil
	})
	svc, err := prospecting.NewService(
		src,
		model,
		nil,
		prospecting.DefaultConfig(),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	if err != nil {
		t.Fatal(err)
	}
	mgr := prospecting.NewJobManager(svc)
	defer mgr.Close()

	ctxA := caller.WithKeyID(context.Background(), "aaaaaaaaaaaa")
	ctxB := caller.WithKeyID(context.Background(), "bbbbbbbbbbbb")

	job, err := mgr.Submit(ctxA, prospecting.Input{Program: program(), Limit: 1, Emails: false}, "json")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if _, err := mgr.Get(ctxB, job.ID); !errors.Is(err, prospecting.ErrJobNotFound) {
		t.Fatalf("other caller must not see job, got %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := mgr.Get(ctxA, job.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.Status == prospecting.JobCompleted {
			if got.Result == nil || len(got.Result.Entries) != 1 {
				t.Fatalf("unexpected job result: %+v", got.Result)
			}
			break
		}
		if got.Status == prospecting.JobFailed {
			t.Fatalf("job failed: %v", got.Err)
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for job completion")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
