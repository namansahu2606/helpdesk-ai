// Package model holds the database models. They mirror the tables created
// by the SQL files in migrations/; GORM only reads and writes them.
package model

import "time"

// Roles a user can have. See the README for what each role may do.
const (
	RoleCustomer = "customer"
	RoleStaff    = "staff"
	RoleAdmin    = "admin"
)

// Roles lists every valid role, in increasing order of rights.
var Roles = []string{RoleCustomer, RoleStaff, RoleAdmin}

// User is an account: a customer who raises tickets, a staff member who
// answers them, or an admin who runs the team.
type User struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Name         string    `gorm:"size:120;not null" json:"name"`
	Email        string    `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash string    `gorm:"not null" json:"-"`
	Role         string    `gorm:"size:20;not null;default:customer" json:"role"`
	CreatedAt    time.Time `json:"created_at"`
}

// RefreshToken is one issued refresh token, stored only as its SHA-256 hash.
type RefreshToken struct {
	ID        uint      `gorm:"primaryKey"`
	UserID    uint      `gorm:"not null;index"`
	TokenHash string    `gorm:"size:64;not null;uniqueIndex"`
	ExpiresAt time.Time `gorm:"not null"`
	CreatedAt time.Time
}
