package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/profause/kupapaybot/pkg/database"
	"github.com/uptrace/bun"
)

var (
	ErrEmpty = errors.New("queue is empty")
	// ErrNotFound is returned when completing a job that no longer exists.
	ErrNotFound = errors.New("job not found")
)

type Store struct {
	db *bun.DB
}

func NewStore(db *database.PostgresSQL) (*Store, error) {
	if db == nil || db.DB == nil {
		return nil, errors.New("queue database is required")
	}

	store := &Store{db: db.DB}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := store.db.NewCreateTable().
		Model((*JobModel)(nil)).
		IfNotExists().
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("create jobs table: %w", err)
	}
	if _, err := store.db.NewCreateIndex().
		Model((*JobModel)(nil)).
		Index("jobs_status_run_at_idx").
		Column("status", "run_at").
		IfNotExists().
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("create jobs_status_run_at_idx: %w", err)
	}
	return store, nil
}

// Enqueue writes a job. The payload is marshalled here so callers pass typed
// structs and never hand-build JSON.
func (s *Store) Enqueue(ctx context.Context, kind Kind, payload any, runAt time.Time) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal %s payload: %w", kind, err)
	}
	if runAt.IsZero() {
		runAt = time.Now().UTC()
	}

	model := &JobModel{
		Kind:        string(kind),
		Payload:     raw,
		Status:      StatusPending,
		MaxAttempts: 5,
		RunAt:       runAt.UTC(),
	}
	if _, err := s.db.NewInsert().Model(model).Exec(ctx); err != nil {
		return fmt.Errorf("insert job: %w", err)
	}
	return nil
}

// Dequeue atomically claims one pending job. SKIP LOCKED lets several bot
// instances drain the same table without handing the same job to two workers.
func (s *Store) Dequeue(ctx context.Context) (*Job, error) {
	model := new(JobModel)
	err := s.db.NewRaw(`
		UPDATE jobs
		SET status = ?, locked_at = now(), attempts = attempts + 1, updated_at = now()
		WHERE id = (
			SELECT id FROM jobs
			WHERE status = ? AND run_at <= now()
			ORDER BY run_at ASC
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, kind, payload, attempts, max_attempts
	`, StatusRunning, StatusPending).Scan(ctx, model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrEmpty
	}
	if err != nil {
		return nil, fmt.Errorf("dequeue job: %w", err)
	}
	return model.toJob(), nil
}

func (s *Store) Complete(ctx context.Context, id interface{}) error {
	result, err := s.db.NewUpdate().
		Model((*JobModel)(nil)).
		Set("status = ?", StatusDone).
		Set("locked_at = NULL").
		Set("updated_at = now()").
		Where("id = ?", id).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("complete job: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("get completed job rows affected: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// Fail schedules a retry with exponential backoff, or parks the job as FAILED
// once attempts are exhausted. It never blocks the queue: the next poll picks
// the row up again when run_at is due.
func (s *Store) Fail(ctx context.Context, job *Job, cause error) error {
	lastError := ""
	if cause != nil {
		lastError = cause.Error()
	}

	status := StatusPending
	runAt := time.Now().UTC().Add(backoff(job.Attempts))
	if job.Attempts >= job.MaxAttempts {
		status = StatusFailed
	}

	if _, err := s.db.NewUpdate().
		Model((*JobModel)(nil)).
		Set("status = ?", status).
		Set("locked_at = NULL").
		Set("last_error = ?", lastError).
		Set("run_at = ?", runAt).
		Set("updated_at = now()").
		Where("id = ?", job.ID).
		Exec(ctx); err != nil {
		return fmt.Errorf("fail job: %w", err)
	}
	return nil
}

// RequeueStale recovers jobs owned by a process that died mid-flight.
func (s *Store) RequeueStale(ctx context.Context, olderThan time.Duration) (int, error) {
	result, err := s.db.NewUpdate().
		Model((*JobModel)(nil)).
		Set("status = ?", StatusPending).
		Set("locked_at = NULL").
		Set("updated_at = now()").
		Where("status = ?", StatusRunning).
		Where("locked_at < ?", time.Now().UTC().Add(-olderThan)).
		Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("requeue stale jobs: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("get requeued jobs rows affected: %w", err)
	}
	return int(rows), nil
}

func backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}
	return time.Duration(1<<uint(attempt)) * time.Second
}
