package service

import (
	"context"
	"errors"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

func TestChangeRole(t *testing.T) {
	admin := CurrentUser{ID: 1, Role: model.RoleAdmin}
	tests := []struct {
		name     string
		actor    CurrentUser
		target   uint
		role     string
		wantErr  error
		wantCode string
	}{
		{"admin promotes a customer to staff", admin, 2, model.RoleStaff, nil, ""},
		{"admin makes another admin", admin, 2, model.RoleAdmin, nil, ""},
		{"staff cannot change roles", CurrentUser{ID: 3, Role: model.RoleStaff}, 2, model.RoleStaff, nil, apperr.CodeForbidden},
		{"customer cannot change roles", CurrentUser{ID: 2, Role: model.RoleCustomer}, 2, model.RoleAdmin, nil, apperr.CodeForbidden},
		{"admin cannot change own role", admin, 1, model.RoleCustomer, ErrOwnRoleChange, ""},
		{"unknown role", admin, 2, "owner", nil, apperr.CodeValidationFailed},
		{"unknown user", admin, 99, model.RoleStaff, ErrUserNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeUserStore()
			for _, u := range []model.User{
				{Name: "Meera", Email: "meera@example.com", Role: model.RoleAdmin},
				{Name: "Asha", Email: "asha@example.com", Role: model.RoleCustomer},
				{Name: "Ravi", Email: "ravi@example.com", Role: model.RoleStaff},
			} {
				if _, err := store.Create(context.Background(), u); err != nil {
					t.Fatal(err)
				}
			}
			svc := NewUserService(store)

			got, err := svc.ChangeRole(context.Background(), tt.actor, tt.target, tt.role)

			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.wantCode != "":
				if errCode(err) != tt.wantCode {
					t.Fatalf("err = %v, want code %s", err, tt.wantCode)
				}
			default:
				if err != nil || got.Role != tt.role || store.users[tt.target].Role != tt.role {
					t.Fatalf("ChangeRole = %+v, %v", got, err)
				}
				return
			}
			if store.users[2].Role != model.RoleCustomer {
				t.Error("role changed despite the error")
			}
		})
	}
}

func TestMeAndList(t *testing.T) {
	store := newFakeUserStore()
	u, _ := store.Create(context.Background(), model.User{Name: "Asha", Email: "asha@example.com", Role: model.RoleCustomer})
	svc := NewUserService(store)

	if me, err := svc.Me(context.Background(), CurrentUser{ID: u.ID}); err != nil || me.Email != u.Email {
		t.Errorf("Me = %+v, %v", me, err)
	}
	if _, err := svc.Me(context.Background(), CurrentUser{ID: 42}); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("Me for a deleted user err = %v", err)
	}
	if list, err := svc.List(context.Background()); err != nil || len(list) != 1 {
		t.Errorf("List = %v, %v", list, err)
	}
	if !(CurrentUser{Role: model.RoleAdmin}).IsStaff() || (CurrentUser{Role: model.RoleCustomer}).IsStaff() {
		t.Error("IsStaff is wrong")
	}
}
