// Package push sends notifications to the native apps' devices.
//
// It sits beside the WebSocket hub: Notifier.Wrap returns a Broadcaster that
// forwards every live event to the hub and, for the few events worth
// interrupting someone for, also notifies their devices. Sending is
// best-effort and off the caller's path, like the rest of live events: a slow
// or failing push service never delays the write that raised the event.
//
// Two events notify today:
//   - approval.requested: every device in the org, since anyone in it can decide.
//   - task.transitioned to done: the devices of the user who created the task.
//
// Each provider (FCM for Android, APNs for iPhone) is a Sender. A provider
// with no Sender configured is skipped, so the iPhone's stored tokens wait
// quietly until an APNs sender exists.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/liveevents"
	"github.com/jobshout/server/internal/model"
	ws "github.com/jobshout/server/internal/websocket"
)

// ErrUnregistered means the push service no longer knows the token: the app
// was uninstalled or the token rotated. The token is forgotten.
var ErrUnregistered = errors.New("push: token not registered")

// Message is one notification. Data is what the app reads to decide where a
// tap goes: "kind" is "approval" or "task", plus the matching id.
type Message struct {
	Title string
	Body  string
	Data  map[string]string
	// TTL is how long it is worth delivering. Zero leaves it to the provider.
	TTL time.Duration
}

// Sender delivers to one provider's tokens.
type Sender interface {
	Send(ctx context.Context, token string, m Message) error
}

// Store finds and prunes device tokens; satisfied by
// repository.PushTargetRepository.
type Store interface {
	OrgTargets(ctx context.Context, orgID uuid.UUID) ([]model.PushTarget, error)
	UserTargets(ctx context.Context, userID uuid.UUID) ([]model.PushTarget, error)
	Forget(ctx context.Context, token string) error
}

// Lookups give a notification its wording and recipient. Either may be nil.
type Lookups struct {
	// AgentName returns the agent's display name, or "".
	AgentName func(ctx context.Context, id uuid.UUID) string
	// TaskCreator returns the user who created the task, or nil.
	TaskCreator func(ctx context.Context, id uuid.UUID) *uuid.UUID
}

// Notifier turns live events into notifications.
type Notifier struct {
	senders map[string]Sender
	store   Store
	look    Lookups
	logger  *zap.Logger
	// slots bounds concurrent sends; an event that finds none free is dropped.
	slots   chan struct{}
	timeout time.Duration
}

// NewNotifier builds a Notifier. senders is keyed by provider
// (model.PushProviderFCM, model.PushProviderAPNs).
func NewNotifier(senders map[string]Sender, store Store, look Lookups, logger *zap.Logger) *Notifier {
	return &Notifier{
		senders: senders,
		store:   store,
		look:    look,
		logger:  logger,
		slots:   make(chan struct{}, 16),
		timeout: 30 * time.Second,
	}
}

// Enabled reports whether any provider can send.
func (n *Notifier) Enabled() bool { return n != nil && len(n.senders) > 0 }

// Wrap returns a Broadcaster that forwards to out and notifies devices.
func (n *Notifier) Wrap(out liveevents.Broadcaster) liveevents.Broadcaster {
	return wrapped{out: out, n: n}
}

type wrapped struct {
	out liveevents.Broadcaster
	n   *Notifier
}

func (w wrapped) BroadcastToOrg(orgID string, ev ws.Event) {
	w.out.BroadcastToOrg(orgID, ev)
	if !interesting(ev.Type) {
		return
	}
	select {
	case w.n.slots <- struct{}{}:
	default:
		w.n.logger.Warn("push: busy, dropping notification", zap.String("type", ev.Type))
		return
	}
	go func() {
		defer func() { <-w.n.slots }()
		ctx, cancel := context.WithTimeout(context.Background(), w.n.timeout)
		defer cancel()
		w.n.Handle(ctx, orgID, ev)
	}()
}

func interesting(t string) bool {
	return t == liveevents.EventApprovalRequested || t == ws.EventTaskTransitioned
}

// Handle notifies for one event, synchronously.
func (n *Notifier) Handle(ctx context.Context, orgID string, ev ws.Event) {
	msg, targets, err := n.plan(ctx, orgID, ev)
	if err != nil {
		n.logger.Warn("push: finding recipients", zap.String("type", ev.Type), zap.Error(err))
		return
	}
	for _, t := range targets {
		s := n.senders[t.Provider]
		if s == nil {
			continue
		}
		err := s.Send(ctx, t.Token, msg)
		switch {
		case err == nil:
		case errors.Is(err, ErrUnregistered):
			if ferr := n.store.Forget(ctx, t.Token); ferr != nil {
				n.logger.Warn("push: forgetting token", zap.Error(ferr))
			}
		default:
			n.logger.Warn("push: send failed", zap.String("provider", t.Provider), zap.String("type", ev.Type), zap.Error(err))
		}
	}
}

// plan decides what to say and to whom. No targets means no notification.
func (n *Notifier) plan(ctx context.Context, orgID string, ev ws.Event) (Message, []model.PushTarget, error) {
	switch ev.Type {
	case liveevents.EventApprovalRequested:
		var p liveevents.ApprovalPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return Message{}, nil, fmt.Errorf("decoding approval: %w", err)
		}
		org, err := uuid.Parse(orgID)
		if err != nil {
			return Message{}, nil, fmt.Errorf("org id: %w", err)
		}
		who := "An agent"
		if id, err := uuid.Parse(p.AgentID); err == nil && n.look.AgentName != nil {
			if name := n.look.AgentName(ctx, id); name != "" {
				who = name
			}
		}
		targets, err := n.store.OrgTargets(ctx, org)
		return Message{
			Title: "Approval needed",
			Body:  fmt.Sprintf("%s wants to run %s", who, p.ToolName),
			Data:  map[string]string{"kind": "approval", "approval_id": p.ApprovalID},
		}, targets, err

	case ws.EventTaskTransitioned:
		var p ws.TaskTransitionedPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return Message{}, nil, fmt.Errorf("decoding task: %w", err)
		}
		if p.NewStatus != "done" || p.OldStatus == "done" || n.look.TaskCreator == nil {
			return Message{}, nil, nil
		}
		id, err := uuid.Parse(p.TaskID)
		if err != nil {
			return Message{}, nil, fmt.Errorf("task id: %w", err)
		}
		creator := n.look.TaskCreator(ctx, id)
		if creator == nil {
			return Message{}, nil, nil
		}
		targets, err := n.store.UserTargets(ctx, *creator)
		return Message{
			Title: "Task done",
			Body:  p.TaskTitle,
			Data:  map[string]string{"kind": "task", "task_id": p.TaskID},
		}, targets, err
	}
	return Message{}, nil, nil
}
