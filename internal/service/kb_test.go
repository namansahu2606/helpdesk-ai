package service

import (
	"context"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// fakeKBStore keeps articles in a map and records the last search.
type fakeKBStore struct {
	articles   map[uint]model.KBArticle
	nextID     uint
	lastSearch string
}

func newFakeKBStore() *fakeKBStore {
	return &fakeKBStore{articles: map[uint]model.KBArticle{}}
}

func (f *fakeKBStore) Create(_ context.Context, a model.KBArticle) (model.KBArticle, error) {
	f.nextID++
	a.ID = f.nextID
	f.articles[a.ID] = a
	return a, nil
}

func (f *fakeKBStore) FindByID(_ context.Context, id uint) (model.KBArticle, error) {
	a, ok := f.articles[id]
	if !ok {
		return model.KBArticle{}, repository.ErrNotFound
	}
	return a, nil
}

func (f *fakeKBStore) List(context.Context) ([]model.KBArticle, error) {
	out := []model.KBArticle{}
	for _, a := range f.articles {
		out = append(out, a)
	}
	return out, nil
}

func (f *fakeKBStore) Update(_ context.Context, a model.KBArticle) (model.KBArticle, error) {
	if _, ok := f.articles[a.ID]; !ok {
		return model.KBArticle{}, repository.ErrNotFound
	}
	f.articles[a.ID] = a
	return a, nil
}

func (f *fakeKBStore) Delete(_ context.Context, id uint) error {
	if _, ok := f.articles[id]; !ok {
		return repository.ErrNotFound
	}
	delete(f.articles, id)
	return nil
}

func (f *fakeKBStore) Search(_ context.Context, q string, _ int) ([]model.KBArticle, error) {
	f.lastSearch = q
	return []model.KBArticle{}, nil
}

func TestKBAccess(t *testing.T) {
	store := newFakeKBStore()
	kb := NewKBService(store)
	ctx := context.Background()

	a, err := kb.Create(ctx, meera, "  Refund policy  ", "Refunds take 5 business days.")
	if err != nil || a.Title != "Refund policy" {
		t.Fatalf("admin create = %+v, %v", a, err)
	}

	// Customers: no access at all.
	if _, err := kb.List(ctx, asha, ""); errCode(err) != apperr.CodeForbidden {
		t.Errorf("customer list err = %v", err)
	}
	if _, err := kb.Get(ctx, asha, a.ID); errCode(err) != apperr.CodeForbidden {
		t.Errorf("customer get err = %v", err)
	}

	// Staff: read only.
	if got, err := kb.Get(ctx, ravi, a.ID); err != nil || got.ID != a.ID {
		t.Errorf("staff get = %+v, %v", got, err)
	}
	if _, err := kb.Create(ctx, ravi, "Title", "Body text here."); errCode(err) != apperr.CodeForbidden {
		t.Errorf("staff create err = %v", err)
	}
	if _, err := kb.Update(ctx, ravi, a.ID, "Title", "Body text here."); errCode(err) != apperr.CodeForbidden {
		t.Errorf("staff update err = %v", err)
	}
	if err := kb.Delete(ctx, ravi, a.ID); errCode(err) != apperr.CodeForbidden {
		t.Errorf("staff delete err = %v", err)
	}
}

func TestKBListSearchesWhenQueryGiven(t *testing.T) {
	store := newFakeKBStore()
	kb := NewKBService(store)
	ctx := context.Background()
	_, _ = kb.Create(ctx, meera, "Refund policy", "Refunds take 5 business days.")

	if got, _ := kb.List(ctx, ravi, "   "); len(got) != 1 || store.lastSearch != "" {
		t.Errorf("blank q should list all: %v, searched %q", got, store.lastSearch)
	}
	if _, _ = kb.List(ctx, ravi, " refund "); store.lastSearch != "refund" {
		t.Errorf("search q = %q", store.lastSearch)
	}
}

func TestKBValidationAndNotFound(t *testing.T) {
	kb := NewKBService(newFakeKBStore())
	ctx := context.Background()

	_, err := kb.Create(ctx, meera, "ab", "short")
	if errCode(err) != apperr.CodeValidationFailed {
		t.Fatalf("err = %v", err)
	}
	if d := err.(*apperr.Error).Details; d["title"] == "" || d["body"] == "" {
		t.Errorf("details = %v", d)
	}
	if _, err := kb.Get(ctx, ravi, 99); errCode(err) != apperr.CodeNotFound {
		t.Errorf("get missing = %v", err)
	}
	if _, err := kb.Update(ctx, meera, 99, "Title", "Body text here."); errCode(err) != apperr.CodeNotFound {
		t.Errorf("update missing = %v", err)
	}
	if err := kb.Delete(ctx, meera, 99); errCode(err) != apperr.CodeNotFound {
		t.Errorf("delete missing = %v", err)
	}
}
