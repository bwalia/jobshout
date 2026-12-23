package receptionist

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/integration"
	"github.com/jobshout/server/internal/model"
)

// Channels are a workspace's notification channels (Slack, Teams), the same
// ones task notifications use.
type Channels interface {
	ListByOrg(ctx context.Context, orgID uuid.UUID) ([]model.NotificationConfig, error)
}

// AdapterFor builds the sender for a channel; integration.Registry's
// GetNotification.
type AdapterFor func(model.NotificationConfig) (integration.NotificationAdapter, error)

// UseAlerts turns on call notifications.
func (s *Service) UseAlerts(c Channels, a AdapterFor) { s.channels, s.adapter = c, a }

// Channel is a channel to choose from. Its address is a secret, so it is not
// here.
type Channel struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Enabled bool      `json:"enabled"`
}

// AlertChannels lists the workspace's channels.
func (s *Service) AlertChannels(ctx context.Context, orgID uuid.UUID) ([]Channel, error) {
	out := []Channel{}
	if s.channels == nil {
		return out, nil
	}
	list, err := s.channels.ListByOrg(ctx, orgID)
	for _, c := range list {
		out = append(out, Channel{ID: c.ID, Name: c.Name, Type: c.ChannelType, Enabled: c.Enabled})
	}
	return out, err
}

const alertUrgent = "urgent"

var alertKinds = []string{OutcomeMessage, alertUrgent, OutcomeTransferred, OutcomeUnanswered, OutcomeFailed}

func (a *Alerts) validate() error {
	if a.Channels == nil {
		a.Channels = []uuid.UUID{}
	}
	if len(a.On) == 0 {
		a.On = []string{OutcomeMessage, alertUrgent}
	}
	for _, k := range a.On {
		if !slices.Contains(alertKinds, k) {
			return invalid("alerts can be sent on: " + strings.Join(alertKinds, ", "))
		}
	}
	slices.Sort(a.On)
	a.On = slices.Compact(a.On)
	if len(a.Channels) > 10 {
		return invalid("choose up to 10 channels")
	}
	return nil
}

// checkChannels makes sure every channel chosen is the workspace's own.
func (s *Service) checkChannels(ctx context.Context, orgID uuid.UUID, a Alerts) error {
	if len(a.Channels) == 0 {
		return nil
	}
	have, err := s.AlertChannels(ctx, orgID)
	if err != nil {
		return err
	}
	for _, id := range a.Channels {
		if !slices.ContainsFunc(have, func(c Channel) bool { return c.ID == id }) {
			return invalid("that notification channel is not in this workspace")
		}
	}
	return nil
}

// dropGoneChannels takes out of a saved business the channels the workspace no
// longer has.
func (s *Service) dropGoneChannels(ctx context.Context, b *Business) error {
	if len(b.Alerts.Channels) == 0 {
		return nil
	}
	have, err := s.AlertChannels(ctx, b.OrgID)
	if err != nil {
		return err
	}
	b.Alerts.Channels = slices.DeleteFunc(b.Alerts.Channels, func(id uuid.UUID) bool {
		return !slices.ContainsFunc(have, func(c Channel) bool { return c.ID == id })
	})
	return nil
}

func (a Alerts) wants(c *Call) bool {
	return slices.Contains(a.On, c.Outcome) || c.Urgent && slices.Contains(a.On, alertUrgent)
}

const alertTooLate = 24 * time.Hour

func (s *Service) sendAlert(ctx context.Context, d *Delivery) error {
	b, err := s.store.GetBusiness(ctx, d.Scope)
	if err != nil {
		return err
	}
	c, err := s.store.GetCall(ctx, d.Scope, d.CallID)
	if err != nil {
		return err
	}
	if s.now().Sub(c.StartedAt) > alertTooLate {
		return &permanentError{"too late to be useful"}
	}
	if s.channels == nil || s.adapter == nil {
		return errors.New("notifications are not set up on this server")
	}
	list, err := s.channels.ListByOrg(ctx, d.Scope.OrgID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(n model.NotificationConfig) bool { return n.ID == d.ChannelID && n.Enabled })
	if i < 0 || !slices.Contains(b.Alerts.Channels, d.ChannelID) {
		return &permanentError{"the channel was removed or switched off"}
	}
	msgs, err := s.store.CallMessages(ctx, d.Scope, d.CallID)
	if err != nil {
		return err
	}
	a, err := s.adapter(list[i])
	if err != nil {
		return &permanentError{"this kind of channel cannot be used"}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := a.Send(ctx, alertFor(b, c, msgs)); err != nil {
		// The error names the channel's secret address.
		return fmt.Errorf("%s did not take the message", a.Name())
	}
	return nil
}

var alertTitles = map[string]string{
	OutcomeMessage:     "a caller left a message",
	OutcomeTransferred: "a caller was put through",
	OutcomeUnanswered:  "a caller asked something we could not answer",
	OutcomeAnswered:    "a caller's question was answered",
	OutcomeFailed:      "a call was cut short",
	OutcomeNone:        "a call",
}

func alertFor(b *Business, c *Call, msgs []Message) integration.NotificationMessage {
	title := alertTitles[c.Outcome]
	if b.Alerts.Details && len(msgs) > 0 {
		m := msgs[len(msgs)-1]
		title = "message from " + m.CallerName
		if m.CallerName == "" {
			title = "message from a caller"
		}
		if m.Phone != "" {
			title += ", " + m.Phone
		}
		title += ": " + clip(m.Body, 300)
	}
	event := "Phone call"
	if c.Urgent {
		event = "Urgent phone call"
	}
	return integration.NotificationMessage{OrgID: b.OrgID, EventType: event, TaskID: c.ID.String(),
		TaskTitle: plainText(b.Name + ": " + title), Status: c.StartedAt.In(b.location()).Format("Mon 2 Jan 15:04")}
}

// plainText keeps a caller's words from becoming links, mentions or
// formatting in the channel.
func plainText(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune("<>&*_~`|[]@", r) || r < ' ' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
