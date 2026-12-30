package prospecting

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/HumanInitiative/agent-harness-go/internal/domain/outreach"
	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
)

const (
	defaultMaxJobs    = 200
	defaultJobTTL     = time.Hour
	defaultJobWorkers = 2
	defaultJobTimeout = 5 * time.Minute
)

var (
	// ErrJobNotFound means no job exists for the given ID and caller.
	ErrJobNotFound = errors.New("outreach job not found")
	// ErrJobQueueFull means the in-memory job store is saturated by running jobs.
	ErrJobQueueFull = errors.New("outreach job queue is full")
)

// JobStatus is the lifecycle state of an async outreach job.
type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobRunning   JobStatus = "running"
	JobCompleted JobStatus = "completed"
	JobFailed    JobStatus = "failed"
)

// Job is a snapshot of an async outreach shortlist run.
type Job struct {
	ID        string
	Status    JobStatus
	Format    string
	CreatedAt time.Time
	UpdatedAt time.Time
	Result    *outreach.Shortlist
	Err       error
}

type jobEntry struct {
	job   Job
	owner string
}

// JobManager runs outreach shortlist jobs in the background, scoped per API
// key fingerprint, bounded by memory, TTL, and concurrency.
type JobManager struct {
	service *Service
	now     func() time.Time
	ttl     time.Duration
	maxJobs int
	timeout time.Duration

	sem    chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu   sync.Mutex
	jobs map[string]jobEntry
}

// NewJobManager builds a JobManager over service.
func NewJobManager(service *Service) *JobManager {
	now := time.Now
	if service != nil && service.cfg.Now != nil {
		now = service.cfg.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &JobManager{
		service: service,
		now:     now,
		ttl:     defaultJobTTL,
		maxJobs: defaultMaxJobs,
		timeout: defaultJobTimeout,
		sem:     make(chan struct{}, defaultJobWorkers),
		ctx:     ctx,
		cancel:  cancel,
		jobs:    make(map[string]jobEntry),
	}
}

// Close cancels pending/running jobs and waits for background workers to exit.
func (m *JobManager) Close() {
	m.cancel()
	m.wg.Wait()
}

// Submit schedules an outreach run in the background and returns immediately.
func (m *JobManager) Submit(ctx context.Context, in Input, format string) (Job, error) {
	owner := caller.KeyID(ctx)
	now := m.now()

	m.mu.Lock()
	m.pruneExpiredLocked(now)
	if len(m.jobs) >= m.maxJobs {
		m.evictOldestFinishedLocked()
	}
	if len(m.jobs) >= m.maxJobs {
		m.mu.Unlock()
		return Job{}, ErrJobQueueFull
	}
	id := uuid.NewString()
	job := Job{
		ID:        id,
		Status:    JobPending,
		Format:    format,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.jobs[id] = jobEntry{job: job, owner: owner}
	m.mu.Unlock()

	// Preserve caller identity and logging attributes without tying the job
	// lifetime to the originating HTTP request.
	baseCtx := context.WithoutCancel(ctx)
	m.wg.Add(1)
	go m.run(baseCtx, id, in)
	return job, nil
}

// Get returns a snapshot of jobID if it exists and belongs to the caller.
func (m *JobManager) Get(ctx context.Context, jobID string) (Job, error) {
	owner := caller.KeyID(ctx)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(now)
	entry, ok := m.jobs[jobID]
	if !ok || entry.owner != owner {
		return Job{}, ErrJobNotFound
	}
	return entry.job, nil
}

func (m *JobManager) run(baseCtx context.Context, id string, in Input) {
	defer m.wg.Done()

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-m.ctx.Done():
		m.finish(id, nil, context.Canceled)
		return
	}

	m.mu.Lock()
	if entry, ok := m.jobs[id]; ok {
		entry.job.Status = JobRunning
		entry.job.UpdatedAt = m.now()
		m.jobs[id] = entry
	}
	m.mu.Unlock()

	runCtx, cancel := context.WithTimeout(baseCtx, m.timeout)
	defer cancel()
	stopCancel := context.AfterFunc(m.ctx, cancel)
	defer stopCancel()

	list, err := m.service.Run(runCtx, in)
	if err != nil {
		m.finish(id, nil, err)
		return
	}
	cp := list
	m.finish(id, &cp, nil)
}

func (m *JobManager) finish(id string, result *outreach.Shortlist, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.jobs[id]
	if !ok {
		return
	}
	entry.job.UpdatedAt = m.now()
	if err != nil {
		entry.job.Status = JobFailed
		entry.job.Err = err
	} else {
		entry.job.Status = JobCompleted
		entry.job.Result = result
	}
	m.jobs[id] = entry
}

func (m *JobManager) pruneExpiredLocked(now time.Time) {
	for id, entry := range m.jobs {
		if entry.job.Status == JobCompleted || entry.job.Status == JobFailed {
			if now.Sub(entry.job.UpdatedAt) >= m.ttl {
				delete(m.jobs, id)
			}
		}
	}
}

func (m *JobManager) evictOldestFinishedLocked() {
	var oldestID string
	var oldestTime time.Time
	for id, entry := range m.jobs {
		if entry.job.Status != JobCompleted && entry.job.Status != JobFailed {
			continue
		}
		if oldestID == "" || entry.job.UpdatedAt.Before(oldestTime) {
			oldestID, oldestTime = id, entry.job.UpdatedAt
		}
	}
	if oldestID != "" {
		delete(m.jobs, oldestID)
	}
}
