package service

import (
	"context"
	"slices"
	"sync"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// fakeUserStore is an in-memory UserStore. Each test builds a fresh one, so
// tests never share state.
type fakeUserStore struct {
	mu     sync.Mutex
	users  map[uint]model.User
	tokens map[string]model.RefreshToken
	nextID uint
}

func newFakeUserStore() *fakeUserStore {
	return &fakeUserStore{users: map[uint]model.User{}, tokens: map[string]model.RefreshToken{}, nextID: 1}
}

func (f *fakeUserStore) Create(_ context.Context, u model.User) (model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.users {
		if existing.Email == u.Email {
			return model.User{}, repository.ErrDuplicate
		}
	}
	u.ID = f.nextID
	f.nextID++
	f.users[u.ID] = u
	return u, nil
}

func (f *fakeUserStore) FindByEmail(_ context.Context, email string) (model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email == email {
			return u, nil
		}
	}
	return model.User{}, repository.ErrNotFound
}

func (f *fakeUserStore) FindByID(_ context.Context, id uint) (model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[id]
	if !ok {
		return model.User{}, repository.ErrNotFound
	}
	return u, nil
}

func (f *fakeUserStore) List(context.Context) ([]model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []model.User{}
	for _, u := range f.users {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b model.User) int { return int(a.ID) - int(b.ID) })
	return out, nil
}

func (f *fakeUserStore) SetRole(_ context.Context, id uint, role string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[id]
	if !ok {
		return repository.ErrNotFound
	}
	u.Role = role
	f.users[id] = u
	return nil
}

func (f *fakeUserStore) SaveRefreshToken(_ context.Context, t model.RefreshToken) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens[t.TokenHash] = t
	return nil
}

func (f *fakeUserStore) ConsumeRefreshToken(_ context.Context, hash string) (model.RefreshToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tokens[hash]
	if !ok {
		return model.RefreshToken{}, repository.ErrNotFound
	}
	delete(f.tokens, hash)
	return t, nil
}

func (f *fakeUserStore) DeleteRefreshToken(_ context.Context, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tokens, hash)
	return nil
}

// fakeTicketStore is an in-memory TicketStore. It records the last list
// filter so tests can check how the service scoped a query.
type fakeTicketStore struct {
	mu         sync.Mutex
	tickets    map[uint]model.Ticket
	messages   []model.Message
	nextID     uint
	lastFilter repository.TicketFilter
}

func newFakeTicketStore() *fakeTicketStore {
	return &fakeTicketStore{tickets: map[uint]model.Ticket{}, nextID: 1}
}

func (f *fakeTicketStore) Create(_ context.Context, t model.Ticket) (model.Ticket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t.ID = f.nextID
	f.nextID++
	f.tickets[t.ID] = t
	return t, nil
}

func (f *fakeTicketStore) FindByID(_ context.Context, id uint) (model.Ticket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tickets[id]
	if !ok {
		return model.Ticket{}, repository.ErrNotFound
	}
	return t, nil
}

func (f *fakeTicketStore) FindWithMessages(ctx context.Context, id uint) (model.Ticket, error) {
	t, err := f.FindByID(ctx, id)
	if err != nil {
		return t, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.messages {
		if m.TicketID == id {
			t.Messages = append(t.Messages, m)
		}
	}
	return t, nil
}

func (f *fakeTicketStore) List(_ context.Context, filter repository.TicketFilter) ([]model.Ticket, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastFilter = filter
	out := []model.Ticket{}
	for _, t := range f.tickets {
		if filter.CustomerID != 0 && t.CustomerID != filter.CustomerID {
			continue
		}
		if filter.Status != "" && t.Status != filter.Status {
			continue
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b model.Ticket) int { return int(a.ID) - int(b.ID) })
	return out, int64(len(out)), nil
}

func (f *fakeTicketStore) Save(_ context.Context, t model.Ticket) (model.Ticket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tickets[t.ID] = t
	return t, nil
}

func (f *fakeTicketStore) AddMessage(_ context.Context, m model.Message, t model.Ticket) (model.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m.ID = uint(len(f.messages) + 1)
	f.messages = append(f.messages, m)
	f.tickets[t.ID] = t
	return m, nil
}

// fakeQueue records which tickets were queued for triage.
type fakeQueue struct {
	mu  sync.Mutex
	ids []uint
}

func (q *fakeQueue) Enqueue(id uint) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ids = append(q.ids, id)
	return true
}
