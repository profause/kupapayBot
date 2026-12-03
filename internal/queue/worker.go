package queue

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"go.uber.org/fx"
)

// Processor executes one job. Implementations must be safe for concurrent use;
// the queue serialises jobs that share a LockKey.
type Processor interface {
	Process(ctx context.Context, job *Job) error
}

// KeyedProcessor optionally exposes a lock key (for the bot: the WhatsApp id),
// so two messages from the same sender never interleave state transitions.
type KeyedProcessor interface {
	LockKey(job *Job) string
}

type Runner struct {
	store     *Store
	processor Processor
	log       *logger.Logger

	concurrency int
	poll        time.Duration
}

type RunnerParams struct {
	fx.In

	Lifecycle fx.Lifecycle
	Store     *Store
	Processor Processor
	Config    *config.Config
	Logger    *logger.Logger
}

func NewRunner(p RunnerParams) (*Runner, error) {
	if p.Store == nil {
		return nil, errors.New("queue store is required")
	}
	if p.Processor == nil {
		return nil, errors.New("queue processor is required")
	}

	concurrency := p.Config.Bot.WorkerConcurrency
	if concurrency < 1 {
		concurrency = 1
	}
	poll := time.Duration(p.Config.Bot.WorkerPollInterval) * time.Millisecond
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}

	r := &Runner{
		store:       p.Store,
		processor:   p.Processor,
		log:         p.Logger,
		concurrency: concurrency,
		poll:        poll,
	}
	r.register(p.Lifecycle)
	return r, nil
}

func (r *Runner) register(lc fx.Lifecycle) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			if n, err := r.store.RequeueStale(ctx, 30*time.Minute); err != nil {
				r.log.Errorw("failed to requeue stale jobs", "error", err)
			} else if n > 0 {
				r.log.Infow("requeued stale jobs", "count", n)
			}
			go func() {
				defer close(done)
				r.run(ctx)
			}()
			return nil
		},
		OnStop: func(stopCtx context.Context) error {
			cancel()
			select {
			case <-done:
			case <-stopCtx.Done():
				r.log.Warnw("queue runner did not stop before shutdown deadline")
			}
			return nil
		},
	})
}

// run is a single dispatcher feeding a fixed worker pool. Polling (rather than
// LISTEN/NOTIFY) keeps the scaffold dependency-free; swap it for SKIP LOCKED
// polling at this scale is well within Postgres' comfort zone.
func (r *Runner) run(ctx context.Context) {
	jobs := make(chan *Job, r.concurrency*2)
	locks := newKeyedLock()

	var workers sync.WaitGroup
	for i := 0; i < r.concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for job := range jobs {
				r.handle(ctx, job, locks)
			}
		}()
	}

	ticker := time.NewTicker(r.poll)
	defer ticker.Stop()

dispatch:
	for {
		select {
		case <-ctx.Done():
			break dispatch
		default:
		}

		for {
			job, err := r.store.Dequeue(ctx)
			if errors.Is(err, ErrEmpty) {
				break
			}
			if err != nil {
				r.log.Errorw("failed to dequeue job", "error", err)
				break
			}
			select {
			case jobs <- job:
			case <-ctx.Done():
				break dispatch
			}
		}

		select {
		case <-ctx.Done():
			break dispatch
		case <-ticker.C:
		}
	}

	close(jobs)
	workers.Wait()
}

func (r *Runner) handle(ctx context.Context, job *Job, locks *keyedLock) {
	var unlock func()
	if keyed, ok := r.processor.(KeyedProcessor); ok {
		if key := keyed.LockKey(job); key != "" {
			unlock = locks.Lock(key)
		}
	}
	if unlock != nil {
		defer unlock()
	}

	if err := r.processor.Process(ctx, job); err != nil {
		r.log.Errorw("job failed", "job_id", job.ID, "kind", string(job.Kind), "attempt", job.Attempts, "error", err)
		if failErr := r.store.Fail(ctx, job, err); failErr != nil {
			r.log.Errorw("failed to record job failure", "job_id", job.ID, "error", failErr)
		}
		return
	}

	if err := r.store.Complete(ctx, job.ID); err != nil {
		r.log.Errorw("failed to mark job complete", "job_id", job.ID, "error", err)
	}
}

// keyedLock is a ref-counted mutex map. Entries are removed when the last
// waiter leaves so long-running processes do not accumulate one mutex per
// WhatsApp number.
type keyedLock struct {
	mu      sync.Mutex
	entries map[string]*lockEntry
}

type lockEntry struct {
	mu   sync.Mutex
	refs int
}

func newKeyedLock() *keyedLock {
	return &keyedLock{entries: map[string]*lockEntry{}}
}

func (k *keyedLock) Lock(key string) func() {
	k.mu.Lock()
	entry, ok := k.entries[key]
	if !ok {
		entry = &lockEntry{}
		k.entries[key] = entry
	}
	entry.refs++
	k.mu.Unlock()

	entry.mu.Lock()

	return func() {
		entry.mu.Unlock()
		k.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(k.entries, key)
		}
		k.mu.Unlock()
	}
}
