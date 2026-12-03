package triage

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/ai"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"go.uber.org/zap"
)

// Defaults for PoolOptions.
const (
	DefaultTimeout   = 90 * time.Second
	DefaultQueueSize = 100
)

// Store is what the pool needs from the database.
type Store interface {
	Ticket(ctx context.Context, id uint) (model.Ticket, error)
	PendingIDs(ctx context.Context) ([]uint, error)
	SaveDraft(ctx context.Context, d model.AIDraft) error
	MarkFailed(ctx context.Context, ticketID uint, reason string) error
}

// PoolOptions configures a Pool. Zero values get sensible defaults.
type PoolOptions struct {
	Workers   int           // goroutines running triage; keep 1-2 for a local model
	Timeout   time.Duration // budget for one ticket (default 90s)
	QueueSize int           // buffered jobs before Enqueue starts refusing (default 100)
	Model     string        // model name stored on each draft
	Logger    *zap.Logger
}

// Pool runs triage in the background so raising a ticket never waits for
// the model.
//
// The database, not the channel, is the source of truth: a ticket is saved
// with triage_status = pending before it is queued, and stays pending until
// a draft is saved or the run fails. Anything lost from the in-memory queue
// (a full queue, a restart, a shutdown mid-run) is found again by Resume.
type Pool struct {
	jobs   chan uint
	quit   chan struct{} // closed by Stop: take no new jobs
	stop   sync.Once
	wg     sync.WaitGroup
	llm    ai.LLM
	search Searcher
	store  Store
	opts   PoolOptions
	log    *zap.Logger

	// runCtx is the parent of every run. Stop cancels it only when the
	// shutdown deadline passes, to abort runs that are still going.
	runCtx    context.Context
	cancelRun context.CancelFunc
}

// NewPool starts opts.Workers workers.
func NewPool(llm ai.LLM, search Searcher, store Store, opts PoolOptions) *Pool {
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.QueueSize < 1 {
		opts.QueueSize = DefaultQueueSize
	}
	log := opts.Logger
	if log == nil {
		log = zap.NewNop()
	}
	runCtx, cancel := context.WithCancel(context.Background())
	p := &Pool{
		jobs: make(chan uint, opts.QueueSize), quit: make(chan struct{}),
		llm: llm, search: search, store: store, opts: opts, log: log.Named("triage"),
		runCtx: runCtx, cancelRun: cancel,
	}
	for i := 0; i < opts.Workers; i++ {
		p.wg.Add(1)
		go p.worker()
	}
	return p
}

// Enqueue queues a ticket without ever blocking the caller (an HTTP
// request). It returns false if the queue is full or the pool is stopping;
// the ticket then stays pending and the next Resume picks it up.
//
// The jobs channel is never closed, so a late Enqueue during shutdown
// cannot panic with "send on closed channel".
func (p *Pool) Enqueue(ticketID uint) bool {
	select {
	case <-p.quit:
		return false
	default:
	}
	select {
	case p.jobs <- ticketID:
		return true
	default:
		p.log.Warn("triage queue full, ticket left pending", zap.Uint("ticket_id", ticketID))
		return false
	}
}

// Resume queues every ticket still pending in the database. The lookup
// happens now; feeding the queue happens in the background, so a large
// backlog neither blocks startup nor overflows the queue.
func (p *Pool) Resume(ctx context.Context) error {
	ids, err := p.store.PendingIDs(ctx)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	p.log.Info("resuming pending triage", zap.Int("tickets", len(ids)))
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for _, id := range ids {
			select {
			case p.jobs <- id:
			case <-p.quit:
				return
			}
		}
	}()
	return nil
}

// Stop takes no new work, lets running tickets finish until ctx expires,
// then cancels whatever is still running and waits for the workers.
// Tickets that were queued but not started, or cancelled, stay pending and
// are resumed at the next start. Safe to call more than once.
func (p *Pool) Stop(ctx context.Context) {
	p.stop.Do(func() { close(p.quit) })
	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		p.log.Warn("shutdown deadline reached, cancelling running triage")
		p.cancelRun()
		<-done
	}
	p.cancelRun()
}

func (p *Pool) worker() {
	defer p.wg.Done()
	for {
		// Check quit first, so a stopping pool does not start new runs
		// even if jobs are still buffered.
		select {
		case <-p.quit:
			return
		default:
		}
		select {
		case <-p.quit:
			return
		case id := <-p.jobs:
			p.handle(id)
		}
	}
}

// handle triages one ticket and saves the draft or the failure.
func (p *Pool) handle(id uint) {
	log := p.log.With(zap.Uint("ticket_id", id))
	ctx, cancel := context.WithTimeout(p.runCtx, p.opts.Timeout)
	defer cancel()

	t, err := p.store.Ticket(ctx, id)
	if err != nil {
		log.Error("load ticket", zap.Error(err))
		return
	}
	// The same ticket can be queued twice (Resume plus a late Enqueue);
	// only a pending ticket is worth a model run.
	if t.TriageStatus != model.TriagePending {
		log.Debug("skip: triage not pending", zap.String("triage_status", t.TriageStatus))
		return
	}

	log.Info("triage started")
	start := time.Now()
	res, err := Run(ctx, p.llm, p.search, t)
	elapsed := time.Since(start)

	if err != nil {
		if p.runCtx.Err() != nil {
			// Cancelled by shutdown, not the ticket's fault: leave it
			// pending so the next start runs it again.
			log.Warn("triage cancelled by shutdown, left pending", zap.Duration("elapsed", elapsed))
			return
		}
		reason := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "triage timed out after " + p.opts.Timeout.String()
		}
		log.Warn("triage failed", zap.Error(err), zap.Int("steps", res.Steps), zap.Duration("elapsed", elapsed))
		// A fresh context: the run's own may already be expired.
		saveCtx, cancelSave := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelSave()
		if err := p.store.MarkFailed(saveCtx, id, reason); err != nil {
			log.Error("mark triage failed", zap.Error(err))
		}
		return
	}

	saveCtx, cancelSave := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSave()
	err = p.store.SaveDraft(saveCtx, model.AIDraft{
		TicketID:          id,
		SuggestedCategory: res.Category,
		SuggestedPriority: res.Priority,
		Reply:             res.Reply,
		Summary:           res.Summary,
		Model:             p.opts.Model,
		Steps:             res.Steps,
		DurationMS:        elapsed.Milliseconds(),
	})
	if err != nil {
		log.Error("save draft", zap.Error(err))
		return
	}
	log.Info("triage done", zap.String("category", res.Category), zap.String("priority", res.Priority),
		zap.Int("steps", res.Steps), zap.Duration("elapsed", elapsed))
}
