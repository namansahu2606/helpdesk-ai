package triage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/namansahu2606/helpdesk-ai/internal/ai"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

// searchLimit is how many matches each search tool returns. Five is enough
// context for a draft without blowing up the prompt.
const searchLimit = 5

// Searcher is the read-only data the search tools use.
type Searcher interface {
	SimilarResolved(ctx context.Context, q string, limit int) ([]model.Ticket, error)
	SearchKB(ctx context.Context, q string, limit int) ([]model.KBArticle, error)
}

// toolDefs describes the four tools to the model. Enums tell it exactly
// which categories and priorities exist.
var toolDefs = []ai.Tool{
	{Type: "function", Function: ai.FunctionDef{
		Name:        "search_similar_tickets",
		Description: "Search resolved support tickets similar to this one. Returns up to 5 matches with how the team answered.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"a few keywords"}},"required":["query"]}`),
	}},
	{Type: "function", Function: ai.FunctionDef{
		Name:        "search_kb",
		Description: "Search the knowledge base (help articles and policies). Returns up to 5 matches.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"a few keywords"}},"required":["query"]}`),
	}},
	{Type: "function", Function: ai.FunctionDef{
		Name:        "set_triage",
		Description: "Record the category and priority for this ticket.",
		Parameters: json.RawMessage(`{"type":"object","properties":{
			"category":{"type":"string","enum":["billing","technical","account","other"]},
			"priority":{"type":"string","enum":["low","medium","high","urgent"]}},
			"required":["category","priority"]}`),
	}},
	{Type: "function", Function: ai.FunctionDef{
		Name:        "draft_reply",
		Description: "Save the reply a staff member will review before it is sent to the customer.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"reply":{"type":"string"}},"required":["reply"]}`),
	}},
}

// draftState is filled in by the write tools. It lives only in memory;
// nothing is saved unless the whole run succeeds.
type draftState struct {
	category, priority, reply string
	triaged, drafted          bool
}

// toolFuncs builds the tool implementations for one run.
func toolFuncs(search Searcher, st *draftState) map[string]ai.ToolFunc {
	return map[string]ai.ToolFunc{
		"search_similar_tickets": func(ctx context.Context, args json.RawMessage) (string, error) {
			q, err := queryArg(args)
			if err != nil {
				return "", err
			}
			tickets, err := search.SimilarResolved(ctx, q, searchLimit)
			if err != nil {
				return "", errors.New("search failed, try again or continue without it")
			}
			if len(tickets) == 0 {
				return "no results", nil
			}
			return asJSON(ticketMatches(tickets))
		},
		"search_kb": func(ctx context.Context, args json.RawMessage) (string, error) {
			q, err := queryArg(args)
			if err != nil {
				return "", err
			}
			articles, err := search.SearchKB(ctx, q, searchLimit)
			if err != nil {
				return "", errors.New("search failed, try again or continue without it")
			}
			if len(articles) == 0 {
				return "no results", nil
			}
			out := make([]map[string]any, len(articles))
			for i, a := range articles {
				out[i] = map[string]any{"id": a.ID, "title": a.Title, "body": truncate(a.Body, 800)}
			}
			return asJSON(out)
		},
		"set_triage": func(_ context.Context, args json.RawMessage) (string, error) {
			var in struct{ Category, Priority string }
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("arguments must be a JSON object: %v", err)
			}
			in.Category = strings.ToLower(strings.TrimSpace(in.Category))
			in.Priority = strings.ToLower(strings.TrimSpace(in.Priority))
			if !slices.Contains(model.Categories, in.Category) || !slices.Contains(model.Priorities, in.Priority) {
				// The error goes back to the model so it can fix the call.
				return "", fmt.Errorf("category must be one of %v and priority one of %v", model.Categories, model.Priorities)
			}
			st.category, st.priority, st.triaged = in.Category, in.Priority, true
			return "saved", nil
		},
		"draft_reply": func(_ context.Context, args json.RawMessage) (string, error) {
			var in struct{ Reply string }
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("arguments must be a JSON object: %v", err)
			}
			reply := strings.TrimSpace(in.Reply)
			if n := utf8.RuneCountInString(reply); n < 20 || n > 5000 {
				return "", errors.New("reply must be 20-5000 characters")
			}
			st.reply, st.drafted = reply, true
			return "saved", nil
		},
	}
}

// ticketMatches trims resolved tickets to what the model needs: the problem
// and how the team answered (the last public staff reply). Customer IDs,
// emails and internal notes are never included.
func ticketMatches(tickets []model.Ticket) []map[string]any {
	out := make([]map[string]any, len(tickets))
	for i, t := range tickets {
		resolution := ""
		for _, m := range t.Messages {
			if !m.Internal && m.AuthorID != t.CustomerID {
				resolution = m.Body
			}
		}
		out[i] = map[string]any{
			"id":         t.ID,
			"subject":    t.Subject,
			"problem":    truncate(t.Body, 300),
			"category":   t.Category,
			"priority":   t.Priority,
			"resolution": truncate(resolution, 500),
		}
	}
	return out
}

func queryArg(args json.RawMessage) (string, error) {
	var in struct{ Query string }
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("arguments must be a JSON object: %v", err)
	}
	q := strings.TrimSpace(in.Query)
	if q == "" || utf8.RuneCountInString(q) > 200 {
		return "", errors.New("query must be 1-200 characters")
	}
	return q, nil
}

func asJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// truncate shortens s to at most n runes, marking the cut.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
