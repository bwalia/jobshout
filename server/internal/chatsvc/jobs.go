package chatsvc

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/chatagent"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/model"
)

// stoppedNote is what a turn stopped from the Tasks menu says, on its own or
// after the part of the reply that had streamed.
const stoppedNote = "Stopped from the Tasks menu."

// turnJob is one chat turn in the Tasks menu. Its stream wrapper reports the
// live step, keeps the text streamed so far, and notices a failed turn: the
// agent reports a model failure as an error event and a nil error.
type turnJob struct {
	ctx    context.Context
	id     uuid.UUID
	finish jobs.Finish

	mu       sync.Mutex
	out      chatagent.StreamFunc
	partial  strings.Builder
	failed   string
	inTokens bool
	done     bool
}

// trackTurn records a chat turn as a running job. Work run under tj.ctx is
// cancelled when the job is stopped.
func trackTurn(ctx context.Context, orgID, userID, sessionID uuid.UUID, agentID *uuid.UUID, message, source string, out chatagent.StreamFunc) *turnJob {
	uid := userID
	spec := jobs.Spec{
		OrgID:   orgID,
		UserID:  &uid,
		Title:   "Chat: " + clip(message, 60),
		Source:  chatJobSource(source),
		Type:    jobs.TypeChat,
		AgentID: agentID,
		Input:   map[string]any{"session_id": sessionID, "message": clip(message, 500)},
	}
	jctx, id, finish := jobs.Track(ctx, spec)
	jobs.Message(id, "Thinking")
	return &turnJob{ctx: jctx, id: id, finish: finish, out: out}
}

// stopped reports whether the turn was stopped from the Tasks menu.
func (t *turnJob) stopped() bool {
	return errors.Is(context.Cause(t.ctx), jobs.ErrStopped)
}

// cut reports whether a stop cut the turn short: stopped before the agent
// had its answer. A stop that lands after the answer keeps the answer.
func (t *turnJob) cut() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.done && t.stopped()
}

// stream passes the agent's events on and reports the step. Once the turn is
// stopped nothing more reaches the client: the agent unwinding with a
// cancelled context would otherwise show a raw error before the stop note.
func (t *turnJob) stream(ev chatagent.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped() {
		return
	}
	switch ev.Type {
	case chatagent.EventToken:
		t.partial.WriteString(ev.Token)
		if !t.inTokens {
			t.inTokens = true
			jobs.Message(t.id, "Writing the reply")
		}
	case chatagent.EventToolCall:
		t.inTokens = false
		label := ev.Label
		if label == "" {
			label = ev.Tool
		}
		jobs.Message(t.id, "Calling tool: "+label)
	case chatagent.EventToolResult:
		t.inTokens = false
		jobs.Message(t.id, "Thinking")
	case chatagent.EventConfirmation:
		jobs.Message(t.id, "Waiting for your approval")
	case chatagent.EventError:
		t.failed = ev.Error
	case chatagent.EventDone:
		t.failed = ""
		t.done = true
	}
	if t.out != nil {
		t.out(ev)
	}
}

// stoppedResponse is the reply a stopped turn leaves: what had streamed, then
// the stop note. Tools that ran before the stop stay on the record.
func (t *turnJob) stoppedResponse(prev *model.ChatResponse) model.ChatResponse {
	t.mu.Lock()
	partial := strings.TrimSpace(chatagent.SanitiseMessage(t.partial.String()))
	t.mu.Unlock()
	msg := stoppedNote
	if partial != "" {
		msg = partial + "\n\n_" + stoppedNote + "_"
	}
	resp := model.ChatResponse{Message: msg}
	if prev != nil {
		resp.Actions, resp.Entities, resp.Usage = prev.Actions, prev.Entities, prev.Usage
	}
	return resp
}

// end finishes the job: stopped stays stopped, a run error or an error event
// fails it, anything else completes it with a link to the conversation.
func (t *turnJob) end(runErr error, sessionID uuid.UUID) {
	t.mu.Lock()
	failed, done := t.failed, t.done
	t.mu.Unlock()
	switch {
	case t.stopped():
		t.finish(jobs.ErrStopped, nil)
	case !done && errors.Is(t.ctx.Err(), context.DeadlineExceeded):
		t.finish(errors.New("The reply took too long and was stopped."), nil)
	case !done && t.ctx.Err() != nil:
		t.finish(errors.New("Cancelled: the request was closed before the reply was ready."), nil)
	case runErr != nil:
		t.finish(errors.New(chatagent.HumaniseError(runErr)), nil)
	case failed != "":
		t.finish(errors.New(failed), nil)
	default:
		t.finish(nil, chatResult(sessionID))
	}
}

func chatResult(sessionID uuid.UUID) any {
	if sessionID == uuid.Nil {
		return nil
	}
	return jobs.Result{URL: "/chat?session=" + sessionID.String(), Label: "Open chat"}
}

// chatJobSource names where a turn came from, in plain English.
func chatJobSource(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "", model.ChatSourceWeb:
		return "Chat"
	case model.ChatSourceTelegram:
		return "Telegram"
	case model.ChatSourceAPI:
		return "Chat API"
	case "slack":
		return "Slack"
	case "teams":
		return "Teams"
	default:
		s := strings.TrimSpace(source)
		return strings.ToUpper(s[:1]) + s[1:]
	}
}

// clip shortens s to about n characters on a rune boundary, on one line.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}
