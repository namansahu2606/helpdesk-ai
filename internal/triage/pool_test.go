package triage

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/ai"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

// goodLLM triages any ticket in three calls. It decides from the
// conversation alone, so several workers can share it safely.
type goodLLM struct{}

func (goodLLM) Chat(_ context.Context, msgs []ai.Message, _ []ai.Tool) (ai.Message, error) {
	switch ai.Steps(msgs) {
	case 0:
		return use("1", "set_triage", map[string]string{"category": "billing", "priority": "high"}), nil
	case 1:
		return use("2", "draft_reply", map[string]string{"reply": goodReply}), nil
	default:
		return ai.Message{Content: "Customer was charged twice."}, nil
	}
}

// blockingLLM waits until it is released or its context ends, so tests can
// hold a run "in progress".
type blockingLLM struct {
	started chan uint
	release chan struct{}
}

func (b *blockingLLM) Chat(ctx context.Context, msgs []ai.Message, tools []ai.Tool) (ai.Message, error) {
	if ai.Steps(msgs) == 0 {
		b.started <- 1
	}
	select {
	case <-b.release:
		return goodLLM{}.Chat(ctx, msgs, tools)
	case <-ctx.Done():
		return ai.Message{}, ctx.Err()
	}
}

// fakeStore is an in-memory Store. done is signalled after every saved
// draft or failure.
type fakeStore struct {
	mu      sync.Mutex
	tickets map[uint]model.Ticket
	drafts  []model.AIDraft
	failed  map[uint]string
	done    chan uint
}

func newFakeStore(ids ...uint) *fakeStore {
	s := &fakeStore{tickets: map[uint]model.Ticket{}, failed: map[uint]string{}, done: make(chan uint, 100)}
	for _, id := range ids {
		s.tickets[id] = model.Ticket{ID: id, Subject: "Charged twice", Body: "Charged twice this month.", TriageStatus: model.TriagePending}
	}
	return s
}

func (s *fakeStore) Ticket(_ context.Context, id uint) (model.Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tickets[id]
	if !ok {
		return model.Ticket{}, errors.New("not found")
	}
	return t, nil
}

func (s *fakeStore) PendingIDs(context.Context) ([]uint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []uint
	for id, t := range s.tickets {
		if t.TriageStatus == model.TriagePending {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *fakeStore) SaveDraft(_ context.Context, d model.AIDraft) error {
	s.mu.Lock()
	s.drafts = append(s.drafts, d)
	t := s.tickets[d.TicketID]
	t.TriageStatus = model.TriageDone
	s.tickets[d.TicketID] = t
	s.mu.Unlock()
	s.done <- d.TicketID
	return nil
}

func (s *fakeStore) MarkFailed(_ context.Context, id uint, reason string) error {
	s.mu.Lock()
	s.failed[id] = reason
	t := s.tickets[id]
	t.TriageStatus = model.TriageFailed
	s.tickets[id] = t
	s.mu.Unlock()
	s.done <- id
	return nil
}

func (s *fakeStore) status(id uint) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tickets[id].TriageStatus
}

// waitDone waits for n tickets to finish (saved or failed).
func (s *fakeStore) waitDone(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d tickets finished", i, n)
		}
	}
}

func stopNow(p *Pool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p.Stop(ctx)
}

func TestPoolSavesDrafts(t *testing.T) {
	store := newFakeStore(1, 2, 3)
	p := NewPool(goodLLM{}, &fakeSearch{}, store, PoolOptions{Workers: 2, Model: "test-model"})
	defer stopNow(p)

	for _, id := range []uint{1, 2, 3} {
		if !p.Enqueue(id) {
			t.Fatalf("enqueue %d refused", id)
		}
	}
	store.waitDone(t, 3)

	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.drafts) != 3 {
		t.Fatalf("drafts = %d, want 3", len(store.drafts))
	}
	d := store.drafts[0]
	if d.SuggestedCategory != "billing" || d.SuggestedPriority != "high" || d.Reply != goodReply ||
		d.Model != "test-model" || d.Steps != 3 || d.Summary == "" {
		t.Errorf("draft = %+v", d)
	}
}

func TestPoolMarksFailures(t *testing.T) {
	store := newFakeStore(1)
	// A model that never drafts a reply.
	llm := &scriptedLLM{replies: []ai.Message{{Content: "no idea"}, {Content: "still no idea"}}}
	p := NewPool(llm, &fakeSearch{}, store, PoolOptions{Workers: 1})
	defer stopNow(p)

	p.Enqueue(1)
	store.waitDone(t, 1)
	if store.status(1) != model.TriageFailed || store.failed[1] == "" {
		t.Errorf("status = %s, reason = %q", store.status(1), store.failed[1])
	}
}

func TestPoolTimeoutMarksFailed(t *testing.T) {
	store := newFakeStore(1)
	llm := &blockingLLM{started: make(chan uint, 1), release: make(chan struct{})}
	p := NewPool(llm, &fakeSearch{}, store, PoolOptions{Workers: 1, Timeout: 50 * time.Millisecond})
	defer stopNow(p)

	p.Enqueue(1)
	store.waitDone(t, 1)
	if store.failed[1] != "triage timed out after 50ms" {
		t.Errorf("reason = %q", store.failed[1])
	}
}

func TestEnqueueNeverBlocks(t *testing.T) {
	store := newFakeStore(1, 2, 3)
	llm := &blockingLLM{started: make(chan uint, 3), release: make(chan struct{})}
	p := NewPool(llm, &fakeSearch{}, store, PoolOptions{Workers: 1, QueueSize: 1})

	p.Enqueue(1)
	<-llm.started // the only worker is now busy with ticket 1
	if !p.Enqueue(2) {
		t.Fatal("first queued job refused")
	}
	start := time.Now()
	if p.Enqueue(3) {
		t.Fatal("full queue accepted a job")
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Error("Enqueue blocked on a full queue")
	}

	close(llm.release)
	store.waitDone(t, 2)
	stopNow(p)
	// Ticket 3 was refused but is still pending, so Resume would find it.
	if store.status(3) != model.TriagePending {
		t.Errorf("refused ticket status = %s", store.status(3))
	}
	if p.Enqueue(1) {
		t.Error("stopped pool accepted a job")
	}
}

func TestResumeQueuesPendingTickets(t *testing.T) {
	store := newFakeStore(1, 2, 3, 4, 5)
	store.tickets[5] = model.Ticket{ID: 5, TriageStatus: model.TriageDone}
	// A queue smaller than the backlog: Resume must still get every ticket
	// through without blocking.
	p := NewPool(goodLLM{}, &fakeSearch{}, store, PoolOptions{Workers: 1, QueueSize: 1})
	defer stopNow(p)

	if err := p.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	store.waitDone(t, 4)
	for id := uint(1); id <= 4; id++ {
		if store.status(id) != model.TriageDone {
			t.Errorf("ticket %d status = %s", id, store.status(id))
		}
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.drafts) != 4 {
		t.Errorf("drafts = %d, want 4 (ticket 5 was already done)", len(store.drafts))
	}
}

func TestPoolSkipsTicketsNoLongerPending(t *testing.T) {
	store := newFakeStore(1)
	p := NewPool(goodLLM{}, &fakeSearch{}, store, PoolOptions{Workers: 1})
	p.Enqueue(1)
	p.Enqueue(1) // queued twice: the second run must be skipped
	store.waitDone(t, 1)
	stopNow(p)
	if len(store.drafts) != 1 {
		t.Errorf("drafts = %d, want 1", len(store.drafts))
	}
}

func TestStopWaitsForRunningTriage(t *testing.T) {
	store := newFakeStore(1)
	llm := &blockingLLM{started: make(chan uint, 1), release: make(chan struct{})}
	p := NewPool(llm, &fakeSearch{}, store, PoolOptions{Workers: 1})
	p.Enqueue(1)
	<-llm.started

	stopped := make(chan struct{})
	go func() {
		stopNow(p)
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop returned while a ticket was still being triaged")
	case <-time.After(50 * time.Millisecond):
	}
	close(llm.release)
	<-stopped
	if store.status(1) != model.TriageDone {
		t.Errorf("status = %s, want done", store.status(1))
	}
}

func TestStopDeadlineLeavesTicketPending(t *testing.T) {
	store := newFakeStore(1)
	llm := &blockingLLM{started: make(chan uint, 1), release: make(chan struct{})}
	p := NewPool(llm, &fakeSearch{}, store, PoolOptions{Workers: 1})
	p.Enqueue(1)
	<-llm.started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	p.Stop(ctx)
	// Cancelled by shutdown: not the ticket's fault, so it is not marked
	// failed and the next start triages it again.
	if store.status(1) != model.TriagePending {
		t.Errorf("status = %s, want pending", store.status(1))
	}
	p.Stop(ctx) // a second Stop is harmless
}
