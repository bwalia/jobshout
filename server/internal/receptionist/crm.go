package receptionist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/marketingmanager"
)

// Enquiry is one call's message, as the CRM gets it. The transcript is never
// sent.
type Enquiry struct {
	CallID uuid.UUID
	Name   string
	Phone  string
	Email  string
	Notes  string
	// KnownTarget and KnownID are where this caller's lead was last put.
	KnownTarget string
	KnownID     string
}

// CRMCheck says whether a business's CRM is ready to receive leads.
type CRMCheck struct {
	Website string `json:"website"`
	Ready   bool   `json:"ready"`
	Problem string `json:"problem,omitempty"`
}

// CRM is where leads go.
type CRM interface {
	// Sync adds the enquiry to the caller's open lead, or adds a lead. Doing
	// it again for the same call changes nothing.
	Sync(ctx context.Context, orgID uuid.UUID, website string, e Enquiry) (target, id string, err error)
	// Check reads only.
	Check(ctx context.Context, orgID uuid.UUID, website string) error
}

// UseCRM turns on CRM delivery.
func (s *Service) UseCRM(c CRM) { s.crm = c }

// CheckCRM reports whether the business's leads can reach its CRM.
func (s *Service) CheckCRM(ctx context.Context, sc Scope) (*CRMCheck, error) {
	b, err := s.store.GetBusiness(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := &CRMCheck{Website: b.CRMWebsite}
	switch {
	case b.CRMWebsite == "":
		out.Problem = "no CRM is chosen for this business"
	case s.crm == nil:
		out.Problem = "the CRM is not set up on this server"
	default:
		if err := s.crm.Check(ctx, sc.OrgID, b.CRMWebsite); err != nil {
			out.Problem = err.Error()
		}
	}
	out.Ready = out.Problem == ""
	return out, nil
}

// SyncLead sends a lead to the CRM now: its calls not sent yet, and those
// that failed. It reports how many were queued.
func (s *Service) SyncLead(ctx context.Context, sc Scope, id uuid.UUID) (int, error) {
	b, err := s.store.GetBusiness(ctx, sc)
	if err != nil {
		return 0, err
	}
	if _, err := s.store.GetLead(ctx, sc, id); err != nil {
		return 0, err
	}
	if b.CRMWebsite == "" {
		return 0, invalid("choose the business's CRM first (crm_website)")
	}
	return s.store.QueueCRM(ctx, sc, id)
}

func (s *Service) sendCRM(ctx context.Context, d *Delivery) error {
	if s.crm == nil {
		return errors.New("the CRM is not set up on this server")
	}
	b, err := s.store.GetBusiness(ctx, d.Scope)
	if err != nil {
		return err
	}
	if b.CRMWebsite == "" {
		return &permanentError{"the business no longer has a CRM"}
	}
	c, err := s.store.GetCall(ctx, d.Scope, d.CallID)
	if err != nil {
		return err
	}
	if c.LeadID == nil {
		return &permanentError{"the call has no lead"}
	}
	l, err := s.store.GetLead(ctx, d.Scope, *c.LeadID)
	if err != nil {
		return err
	}
	msgs, err := s.store.CallMessages(ctx, d.Scope, d.CallID)
	if err != nil {
		return err
	}
	target, id, err := s.crm.Sync(ctx, d.Scope.OrgID, b.CRMWebsite, Enquiry{CallID: c.ID, Name: l.Name, Phone: l.Phone, Email: l.Email,
		Notes: crmNotes(b, c, msgs), KnownTarget: l.CRMTarget, KnownID: l.CRMLeadID})
	if err != nil {
		return err
	}
	return s.store.LinkCRM(ctx, d.Scope, l.ID, target, id)
}

func crmNotes(b *Business, c *Call, msgs []Message) string {
	var w strings.Builder
	fmt.Fprintf(&w, "Phone call to %s, %s. Taken by the AI Receptionist.", b.Name, c.StartedAt.In(b.location()).Format("Mon 2 Jan 2006 15:04"))
	if c.Urgent {
		w.WriteString("\nThe caller mentioned something urgent.")
	}
	for _, m := range msgs {
		w.WriteString("\n")
		if m.CallerName != "" {
			w.WriteString("From: " + m.CallerName + "\n")
		}
		if m.Phone != "" {
			w.WriteString("Call back on: " + m.Phone + "\n")
		}
		w.WriteString("Message: " + m.Body)
		if !m.Confirmed {
			w.WriteString(" (not confirmed by the caller)")
		}
	}
	return clip(w.String(), 3000)
}

// ─── OpsAPI ─────────────────────────────────────────────────────────────────

const (
	crmLeads = "/api/v2/crm/leads"
	// crmMark is the key, in a CRM lead's metadata, listing our calls on it.
	crmMark = "jobshout_calls"
	// crmMaxNotes is where OpsAPI cuts a lead's notes off.
	crmMaxNotes = 10000
	// crmOpen are the stages of a lead still being worked on. A caller whose
	// last lead was won or lost is a new enquiry, as OpsAPI itself has it.
	crmOpen = "new,contacting,qualified,meeting,nurture"
)

// OpsCRM is the CRM on the org's OpsAPI. It finds the workspace and key the
// way the Marketing Manager does: from the org's own saved website.
type OpsCRM struct{ MM *marketingmanager.Service }

type crmLead struct {
	UUID     string          `json:"uuid"`
	Phone    string          `json:"phone"`
	Notes    string          `json:"notes"`
	Status   string          `json:"status"`
	Metadata json.RawMessage `json:"metadata"`
}

func (l *crmLead) open() bool { return slices.Contains(strings.Split(crmOpen, ","), l.Status) }

// calls are ours already on the lead. An empty Lua table arrives as [].
func (l *crmLead) calls() []string {
	var m map[string]json.RawMessage
	var out []string
	if json.Unmarshal(l.Metadata, &m) == nil {
		_ = json.Unmarshal(m[crmMark], &out)
	}
	return out
}

func (o *OpsCRM) connect(ctx context.Context, orgID uuid.UUID, website string) (*marketingmanager.Client, error) {
	if strings.TrimSpace(website) == "" {
		// Without a name the Marketing Manager picks one. Leads never go
		// anywhere nobody chose.
		return nil, errors.New("no CRM is chosen for this business")
	}
	c, err := o.MM.Connect(ctx, orgID, website)
	if errors.Is(err, marketingmanager.ErrNotConfigured) {
		return nil, fmt.Errorf("the workspace has no usable OpsAPI website called %q: check its address, namespace and API key", website)
	}
	return c, err
}

// Check asks for one lead, then for something only a key that sees every lead
// may read.
func (o *OpsCRM) Check(ctx context.Context, orgID uuid.UUID, website string) error {
	c, err := o.connect(ctx, orgID, website)
	if err != nil {
		return err
	}
	if _, err := c.Do(ctx, http.MethodGet, crmLeads, url.Values{"per_page": {"1"}}, nil, ""); err != nil {
		return crmError(err)
	}
	return seesAll(ctx, c)
}

// seesAll makes sure a search can be believed. Without "manage" OpsAPI hides
// leads given to someone else, and a hidden lead looks like a new caller.
func seesAll(ctx context.Context, c *marketingmanager.Client) error {
	_, err := c.Do(ctx, http.MethodGet, crmLeads+"/intake", nil, nil, "")
	var ae *marketingmanager.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
		return errors.New("the CRM key cannot see leads given to other people, so duplicates could be made: give it the crm_leads \"manage\" permission")
	}
	return crmError(err)
}

// Sync adds an enquiry to the CRM.
func (o *OpsCRM) Sync(ctx context.Context, orgID uuid.UUID, website string, e Enquiry) (string, string, error) {
	c, err := o.connect(ctx, orgID, website)
	if err != nil {
		return "", "", err
	}
	target := strings.ToLower(strings.TrimSpace(website)) + "|" + c.Namespace()
	have, err := find(ctx, c, e, e.KnownTarget == target)
	if err != nil {
		return "", "", crmError(err)
	}
	if have != nil {
		return target, have.UUID, crmError(add(ctx, c, have, e))
	}
	if err := seesAll(ctx, c); err != nil {
		return "", "", err
	}
	id, err := create(ctx, c, e)
	return target, id, crmError(err)
}

// find looks for the caller's open lead: where we last put it, then by phone
// number, however it is written there. With no number there is nothing to go
// on but our own mark, from an attempt whose answer never reached us.
func find(ctx context.Context, c *marketingmanager.Client, e Enquiry, known bool) (*crmLead, error) {
	if known && e.KnownID != "" {
		l, err := get(ctx, c, e.KnownID)
		if err != nil {
			return nil, err
		}
		if l != nil && (l.open() || slices.Contains(l.calls(), e.CallID.String())) {
			return l, nil
		}
	}
	search := e.Phone
	if !strings.HasPrefix(e.Phone, "+") { // withheld, or an internal extension
		search = firstName(e)
	}
	for page := 1; page <= 5; page++ {
		res, err := c.Do(ctx, http.MethodGet, crmLeads, url.Values{"search": {search}, "stage": {crmOpen}, "sort": {"oldest"},
			"per_page": {"200"}, "page": {fmt.Sprint(page)}}, nil, "")
		if err != nil {
			return nil, err
		}
		var list []crmLead
		if err := json.Unmarshal(res.Data, &list); err != nil {
			return nil, fmt.Errorf("the CRM's answer could not be read: %w", err)
		}
		for i := range list {
			n, err := NormaliseNumber(list[i].Phone)
			if err == nil && n == e.Phone && strings.HasPrefix(n, "+") || slices.Contains(list[i].calls(), e.CallID.String()) {
				return get(ctx, c, list[i].UUID)
			}
		}
		if len(list) < 200 {
			break
		}
	}
	return nil, nil
}

// get reads one lead, or nil if it is not there.
func get(ctx context.Context, c *marketingmanager.Client, id string) (*crmLead, error) {
	res, err := c.Do(ctx, http.MethodGet, crmLeads+"/"+url.PathEscape(id), nil, nil, "")
	var ae *marketingmanager.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l crmLead
	if err := json.Unmarshal(res.Data, &l); err != nil || l.UUID == "" {
		return nil, errors.New("the CRM's answer could not be read")
	}
	return &l, nil
}

// add puts the call's note under what is already there. Nothing a person
// wrote is changed: not the name, the stage, the owner or their notes.
func add(ctx context.Context, c *marketingmanager.Client, l *crmLead, e Enquiry) error {
	calls := l.calls()
	if slices.Contains(calls, e.CallID.String()) {
		return nil
	}
	notes := e.Notes
	if old := strings.TrimSpace(l.Notes); old != "" {
		notes = old + "\n\n" + e.Notes
	}
	if len(notes) > crmMaxNotes {
		return &permanentError{"the lead's notes in the CRM are full; add this call there by hand"}
	}
	_, err := c.Do(ctx, http.MethodPut, crmLeads+"/"+url.PathEscape(l.UUID), nil,
		map[string]any{"notes": notes, "metadata": map[string]any{crmMark: append(calls, e.CallID.String())}}, "")
	return err
}

func firstName(e Enquiry) string {
	if f := strings.Fields(e.Name); len(f) > 0 {
		return f[0]
	}
	return "Caller"
}

func create(ctx context.Context, c *marketingmanager.Client, e Enquiry) (string, error) {
	body := map[string]any{"first_name": firstName(e), "source": "phone", "notes": e.Notes,
		// For the team to pick up, rather than owned by whoever made the key.
		"unassigned": true, "metadata": map[string]any{crmMark: []string{e.CallID.String()}}}
	if f := strings.Fields(e.Name); len(f) > 1 {
		body["last_name"] = strings.Join(f[1:], " ")
	}
	if strings.HasPrefix(e.Phone, "+") {
		body["phone"] = e.Phone
	}
	if e.Email != "" {
		body["email"] = e.Email
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	// OpsAPI refuses a key reused with other words, so an edited name makes
	// another key; find has then already met the first one.
	sum := sha256.Sum256(raw)
	res, err := c.Do(ctx, http.MethodPost, crmLeads, nil, body, "receptionist-"+e.CallID.String()+"-"+hex.EncodeToString(sum[:8]))
	if err != nil {
		return "", err
	}
	var l crmLead
	if err := json.Unmarshal(res.Data, &l); err != nil || l.UUID == "" {
		return "", errors.New("the CRM did not say which lead it made")
	}
	return l.UUID, nil
}

// crmError puts a refusal in terms of what to do about it. The CRM's own
// words can repeat what was sent, so they are not kept.
func crmError(err error) error {
	var ae *marketingmanager.APIError
	if !errors.As(err, &ae) {
		return err
	}
	switch ae.Status {
	case http.StatusUnauthorized:
		return errors.New("the CRM refused the API key: it is wrong, expired or revoked")
	case http.StatusForbidden:
		return errors.New("the CRM key is not allowed to do this: it needs crm, and crm_leads read, create, update and manage")
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return &permanentError{fmt.Sprintf("the CRM did not accept the lead (%d)", ae.Status)}
	}
	return fmt.Errorf("the CRM is not answering properly (%d)", ae.Status)
}

func isPermanent(err error, p **permanentError) bool { return errors.As(err, p) }
