package triage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/namansahu2606/helpdesk-ai/internal/ai"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

// MaxSteps caps model calls per ticket. A normal run needs three or four
// (search, set_triage + draft_reply, summary).
const MaxSteps = 8

// ErrIncomplete means the model finished without calling both set_triage and
// draft_reply. Such a run is marked failed instead of saving half a draft.
var ErrIncomplete = errors.New("triage: agent finished without a complete draft")

// Result is a finished triage, ready to be saved as an AI draft for review.
type Result struct {
	Category string
	Priority string
	Reply    string
	Summary  string
	Steps    int
	// Transcript is the whole conversation, kept for debugging failed or
	// surprising runs.
	Transcript []ai.Message
}

// Run triages one ticket: the agent searches, sets category and priority,
// drafts a reply and summarises. It returns ErrIncomplete if a required
// tool was never called, and ai.ErrTooManySteps if the model would not
// stop. The caller sets the deadline through ctx.
func Run(ctx context.Context, llm ai.LLM, search Searcher, t model.Ticket) (Result, error) {
	var st draftState
	agent := &ai.Agent{
		LLM:      llm,
		Tools:    toolDefs,
		Funcs:    toolFuncs(search, &st),
		MaxSteps: MaxSteps,
	}

	final, msgs, err := agent.Run(ctx, SystemPrompt, UserPrompt(t))
	// Small local models often stop after one tool call. One reminder
	// naming what is missing usually gets the rest; it shares the same
	// MaxSteps budget, so it cannot turn into a loop.
	if err == nil && len(missingTools(&st)) > 0 {
		msgs = append(msgs, ai.Message{Role: "user", Content: reminder(missingTools(&st))})
		final, msgs, err = agent.Continue(ctx, msgs)
	}
	res := Result{Steps: ai.Steps(msgs), Transcript: msgs}
	if err != nil {
		return res, fmt.Errorf("triage ticket %d: %w", t.ID, err)
	}
	if missing := missingTools(&st); len(missing) > 0 {
		return res, fmt.Errorf("%w (never called %s)", ErrIncomplete, strings.Join(missing, " and "))
	}

	res.Category, res.Priority, res.Reply = st.category, st.priority, st.reply
	res.Summary = summaryLine(final, t.Subject)
	return res, nil
}

// missingTools lists the required tools the model has not completed.
func missingTools(st *draftState) []string {
	var missing []string
	if !st.triaged {
		missing = append(missing, "set_triage")
	}
	if !st.drafted {
		missing = append(missing, "draft_reply")
	}
	return missing
}

// reminder asks the model to finish the job it skipped.
func reminder(missing []string) string {
	return "You have not called " + strings.Join(missing, " and ") +
		" yet. Call it now with the ticket above, then answer with a one-sentence summary."
}

// summaryLine keeps the first non-empty line of the model's final answer,
// capped at 300 characters. If the model said nothing, the subject is a
// reasonable stand-in.
func summaryLine(final, subject string) string {
	for _, line := range strings.Split(final, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return truncate(line, 300)
		}
	}
	return truncate(subject, 300)
}
