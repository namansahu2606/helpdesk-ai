package model

import "time"

// KBArticle is a knowledge-base article: a help page or policy that staff
// and the AI agent quote when answering tickets.
type KBArticle struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Title     string    `gorm:"size:200;not null" json:"title"`
	Body      string    `gorm:"type:text;not null" json:"body"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName keeps GORM from guessing "kb_articles" differently.
func (KBArticle) TableName() string { return "kb_articles" }
