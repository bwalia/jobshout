package receptionist

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/marketingmanager"
	"github.com/jobshout/server/internal/model"
)

// fakeOps answers as OpsAPI's lead routes do (lapis/routes/crm-leads.lua,
// helper/idempotency.lua). crm_live_test.go runs the same checks against the
// real thing.
type fakeOps struct {
	mu     sync.Mutex
	leads  []*fakeLead
	seen   map[string][2]string // idempotency key -> request, answer
	manage bool
	key    string
	status int                       // answer everything with this
	lose   int                       // do the next n creates, but lose the answer
	hits   map[string]int            // "POST /leads" -> count
	slug   string                    // namespace served
	before func(method, path string) // runs outside the lock
}

type fakeLead struct {
	UUID     string         `json:"uuid"`
	First    string         `json:"first_name"`
	Last     string         `json:"last_name"`
	Phone    string         `json:"phone"`
	Notes    string         `json:"notes"`
	Status   string         `json:"status"`
	Source   string         `json:"source"`
	Metadata map[string]any `json:"metadata"`
	hidden   bool           // given to someone else
}

func newOps() *fakeOps {
	return &fakeOps{seen: map[string][2]string{}, manage: true, key: "opsk_" + strings.Repeat("t", 12), hits: map[string]int{}, slug: "shop"}
}

func (f *fakeOps) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.before != nil {
		f.before(r.Method, r.URL.Path)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	send := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	bad := func(status int, msg string) { send(status, map[string]any{"success": false, "error": msg}) }
	path := strings.TrimPrefix(r.URL.Path, crmLeads)
	f.hits[r.Method+" "+strings.SplitN(path+"/", "/", 3)[0]]++
	switch {
	case f.status != 0:
		bad(f.status, "refused "+r.Header.Get("Authorization"))
		return
	case r.Header.Get("Authorization") != "Bearer "+f.key, r.Header.Get("X-Namespace-Slug") != f.slug:
		bad(401, "Invalid API key")
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	str := func(k string) string { s, _ := body[k].(string); return s }
	switch {
	case path == "/intake":
		if !f.manage {
			bad(403, "Permission denied")
			return
		}
		send(200, map[string]any{"success": true, "data": map[string]any{}})
	case path == "" && r.Method == "GET":
		q := r.URL.Query()
		digits := strings.TrimPrefix(strings.TrimLeft(strings.Map(func(r rune) rune {
			if r < '0' || r > '9' {
				return -1
			}
			return r
		}, q.Get("search")), "0"), "44")
		out := []*fakeLead{}
		for _, l := range f.leads {
			hit := strings.Contains(l.First+" "+l.Last, q.Get("search")) || digits != "" && strings.Contains(strings.ReplaceAll(l.Phone, " ", ""), digits)
			if hit && (f.manage || !l.hidden) && strings.Contains(q.Get("stage"), l.Status) {
				out = append(out, l)
			}
		}
		send(200, map[string]any{"success": true, "data": out})
	case path == "" && r.Method == "POST":
		raw, _ := json.Marshal(body)
		k := r.Header.Get("Idempotency-Key")
		if was, ok := f.seen[k]; ok && k != "" {
			if was[0] != string(raw) {
				bad(422, "This Idempotency-Key was already used for a different request")
				return
			}
			w.WriteHeader(201)
			_, _ = w.Write([]byte(was[1]))
			return
		}
		meta, _ := body["metadata"].(map[string]any)
		l := &fakeLead{UUID: uuid.NewString(), First: str("first_name"), Last: str("last_name"), Phone: str("phone"), Notes: str("notes"),
			Status: "new", Source: str("source"), Metadata: meta}
		f.leads = append(f.leads, l)
		ans, _ := json.Marshal(map[string]any{"success": true, "data": l})
		f.seen[k] = [2]string{string(raw), string(ans)}
		if f.lose > 0 {
			f.lose--
			bad(502, "gateway")
			return
		}
		w.WriteHeader(201)
		_, _ = w.Write(ans)
	default:
		for _, l := range f.leads {
			if "/"+l.UUID != path || !f.manage && l.hidden {
				continue
			}
			if r.Method == "PUT" {
				if n := str("notes"); n != "" {
					l.Notes = n
				}
				m, _ := body["metadata"].(map[string]any)
				for k, v := range m {
					l.Metadata[k] = v
				}
			}
			send(200, map[string]any{"success": true, "data": l})
			return
		}
		bad(404, "Lead not found")
	}
}

type sites struct {
	list map[uuid.UUID][]model.Integration
}

func (s *sites) ListByOrg(_ context.Context, org uuid.UUID) ([]model.Integration, error) {
	return s.list[org], nil
}

func (s *sites) add(org uuid.UUID, name, base, ns, key string) {
	s.list[org] = append(s.list[org], model.Integration{OrgID: org, Name: name, Provider: model.ProviderOpsAPI, BaseURL: base,
		Config: map[string]any{"namespace_slug": ns}, Credentials: map[string]any{"api_key": key}})
}

func opsRig(t *testing.T) (*fakeOps, *OpsCRM, uuid.UUID, *sites) {
	f := newOps()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	org, st := uuid.New(), &sites{list: map[uuid.UUID][]model.Integration{}}
	st.add(org, "Shop", srv.URL, f.slug, f.key)
	return f, &OpsCRM{MM: &marketingmanager.Service{Integrations: st}}, org, st
}

func enquiry(name, phone, notes string) Enquiry {
	return Enquiry{CallID: uuid.New(), Name: name, Phone: phone, Notes: notes}
}

func TestCRM_NewCallerThenSameCallerAgain(t *testing.T) {
	f, crm, org, _ := opsRig(t)
	ctx := context.Background()
	e := enquiry("Sam Taylor", "+447700900123", "First call")
	target, id, err := crm.Sync(ctx, org, "Shop", e)
	if err != nil || len(f.leads) != 1 {
		t.Fatalf("%v, %d leads", err, len(f.leads))
	}
	l := f.leads[0]
	if l.First != "Sam" || l.Last != "Taylor" || l.Phone != e.Phone || l.Source != "phone" || l.UUID != id {
		t.Errorf("lead %+v", l)
	}
	// The same call again, as after a crash.
	if _, again, err := crm.Sync(ctx, org, "Shop", e); err != nil || again != id || len(f.leads) != 1 || l.Notes != "First call" {
		t.Errorf("sent twice: %v %d leads %q", err, len(f.leads), l.Notes)
	}
	// They ring again; meanwhile a person has edited the lead.
	l.First, l.Notes = "Samantha", "First call\nQuoted £200"
	e2 := enquiry("Sam", e.Phone, "Second call")
	e2.KnownTarget, e2.KnownID = target, id
	for range 2 {
		if _, _, err := crm.Sync(ctx, org, "Shop", e2); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.leads) != 1 || l.First != "Samantha" || l.Notes != "First call\nQuoted £200\n\nSecond call" {
		t.Errorf("%d leads, %+v", len(f.leads), l)
	}
}

func TestCRM_FindsAnExistingLeadHoweverItsNumberIsWritten(t *testing.T) {
	for _, phone := range []string{"07700900123", "07700 900123", "+447700900123", "+44 (0)7700 900123", "00447700900123"} {
		f, crm, org, _ := opsRig(t)
		f.leads = []*fakeLead{
			{UUID: "other", First: "Al", Phone: "+4477009001234", Status: "new", Metadata: map[string]any{}},
			{UUID: "theirs", First: "Sam", Phone: phone, Status: "qualified", Metadata: map[string]any{}}}
		// OpsAPI strips everything but digits before it compares.
		f.leads[1].Phone = strings.NewReplacer("(0)", "").Replace(phone)
		if _, id, err := crm.Sync(context.Background(), org, "Shop", enquiry("Sam", "+447700900123", "Hi")); err != nil || id != "theirs" || len(f.leads) != 2 {
			t.Errorf("%s: got %q, %v, %d leads", phone, id, err, len(f.leads))
		}
	}
}

func TestCRM_LostAnswerDoesNotMakeASecondLead(t *testing.T) {
	for _, phone := range []string{"+447700900123", "", "201"} {
		f, crm, org, _ := opsRig(t)
		f.lose = 1
		e := enquiry("Sam Taylor", phone, "Hello")
		// The client tries again by itself, with the same key.
		_, id, err := crm.Sync(context.Background(), org, "Shop", e)
		if err != nil || len(f.leads) != 1 || id != f.leads[0].UUID {
			t.Fatalf("phone %q: %v, %d leads", phone, err, len(f.leads))
		}
		// A day later, with the CRM's memory of the key gone and the name corrected.
		f.seen = map[string][2]string{}
		if _, again, err := crm.Sync(context.Background(), org, "Shop", e); err != nil || again != id || len(f.leads) != 1 {
			t.Errorf("phone %q, later: %v, %d leads", phone, err, len(f.leads))
		}
	}
}

func TestCRM_WithheldNumbersAreNotMerged(t *testing.T) {
	f, crm, org, _ := opsRig(t)
	for range 2 {
		if _, _, err := crm.Sync(context.Background(), org, "Shop", enquiry("Sam", "", "Hello")); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.leads) != 2 {
		t.Errorf("two people called Sam became %d lead(s)", len(f.leads))
	}
}

func TestCRM_ClosedLeadMeansANewEnquiry(t *testing.T) {
	f, crm, org, _ := opsRig(t)
	e := enquiry("Sam", "+447700900123", "One")
	target, id, _ := crm.Sync(context.Background(), org, "Shop", e)
	for _, status := range []string{"converted", "lost"} {
		f.leads[len(f.leads)-1].Status = status
		n := enquiry("Sam", e.Phone, "Another job")
		n.KnownTarget, n.KnownID = target, id
		_, got, err := crm.Sync(context.Background(), org, "Shop", n)
		if err != nil || got == id {
			t.Errorf("%s: %v, went to the closed lead", status, err)
		}
		id = got
	}
}

// A key that cannot see every lead cannot rule out a duplicate, so it may not
// add one.
func TestCRM_KeyThatCannotSeeEveryLeadAddsNothing(t *testing.T) {
	f, crm, org, _ := opsRig(t)
	f.manage = false
	f.leads = []*fakeLead{{UUID: "x", First: "Sam", Phone: "+447700900123", Status: "new", hidden: true, Metadata: map[string]any{}}}
	_, _, err := crm.Sync(context.Background(), org, "Shop", enquiry("Sam", "+447700900123", "Hi"))
	if err == nil || !strings.Contains(err.Error(), "manage") || len(f.leads) != 1 {
		t.Errorf("%v, %d leads", err, len(f.leads))
	}
	if err := crm.Check(context.Background(), org, "Shop"); err == nil || !strings.Contains(err.Error(), "manage") {
		t.Errorf("check: %v", err)
	}
	f.manage = true
	if err := crm.Check(context.Background(), org, "Shop"); err != nil {
		t.Errorf("check with manage: %v", err)
	}
	if f.hits["POST "] != 0 || f.hits["PUT "] != 0 {
		t.Errorf("a check or refusal wrote something: %v", f.hits)
	}
}

func TestCRM_OnlyTheChosenWebsiteOfTheSameWorkspace(t *testing.T) {
	f, crm, org, st := opsRig(t)
	other := newOps()
	other.slug = "second"
	srv := httptest.NewServer(other)
	defer srv.Close()
	st.add(org, "Second", srv.URL, "second", other.key)
	stranger := uuid.New()
	for _, c := range []struct {
		org  uuid.UUID
		site string
	}{{org, ""}, {org, "Nope"}, {stranger, "Shop"}, {stranger, ""}} {
		if _, _, err := crm.Sync(context.Background(), c.org, c.site, enquiry("Sam", "+447700900123", "Hi")); err == nil {
			t.Errorf("org %s, site %q was accepted", c.org, c.site)
		}
	}
	e := enquiry("Sam", "+447700900123", "Hi")
	target, id, err := crm.Sync(context.Background(), org, "Shop", e)
	if err != nil {
		t.Fatal(err)
	}
	// Pointed at another CRM, the old id is not used there.
	e2 := enquiry("Sam", e.Phone, "Hi again")
	e2.KnownTarget, e2.KnownID = target, id
	t2, id2, err := crm.Sync(context.Background(), org, "Second", e2)
	if err != nil || t2 == target || id2 == id || len(other.leads) != 1 || len(f.leads) != 1 || f.leads[0].Notes != "Hi" {
		t.Errorf("%v; %q %q; %d and %d leads", err, t2, id2, len(f.leads), len(other.leads))
	}
}

func TestCRM_ErrorsSayWhatToDoAndHideTheKey(t *testing.T) {
	for status, want := range map[int]struct {
		perm bool
		says string
	}{401: {false, "API key"}, 403: {false, "crm_leads"}, 400: {true, "did not accept"}, 422: {true, "did not accept"}, 409: {false, "409"}, 500: {false, "500"}} {
		f, crm, org, _ := opsRig(t)
		f.status = status
		_, _, err := crm.Sync(context.Background(), org, "Shop", enquiry("Sam", "+447700900123", "secret words"))
		var p *permanentError
		if err == nil || isPermanent(err, &p) != want.perm || !strings.Contains(err.Error(), want.says) || strings.Contains(err.Error(), f.key) {
			t.Errorf("%d: %v (permanent %v)", status, err, isPermanent(err, &p))
		}
	}
	f, crm, org, _ := opsRig(t)
	f.leads = []*fakeLead{{UUID: "x", Phone: "+447700900123", Status: "new", Notes: strings.Repeat("n", crmMaxNotes), Metadata: map[string]any{}}}
	_, _, err := crm.Sync(context.Background(), org, "Shop", enquiry("Sam", "+447700900123", "Hi"))
	if err == nil || len(f.leads[0].Notes) != crmMaxNotes || !strings.Contains(fmt.Sprint(err), "full") {
		t.Errorf("full notes: %v", err)
	}
}
