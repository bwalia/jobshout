package receptionist

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/marketingmanager"
	"github.com/jobshout/server/internal/model"
)

// TestLiveCRM runs the CRM sync against a real OpsAPI. It writes leads, so
// point it at a test workspace only:
//
//	RECEPTIONIST_CRM_URL, RECEPTIONIST_CRM_NAMESPACE, RECEPTIONIST_CRM_KEY
//	RECEPTIONIST_CRM_WEAK_KEY  optional: a key without crm_leads manage
func TestLiveCRM(t *testing.T) {
	base, ns, key := os.Getenv("RECEPTIONIST_CRM_URL"), os.Getenv("RECEPTIONIST_CRM_NAMESPACE"), os.Getenv("RECEPTIONIST_CRM_KEY")
	if base == "" || ns == "" || key == "" {
		t.Skip("RECEPTIONIST_CRM_* not set")
	}
	ctx, org := context.Background(), uuid.New()
	st := &sites{list: map[uuid.UUID][]model.Integration{}}
	st.add(org, "Test", base, ns, key)
	st.add(org, "Weak", base, ns, os.Getenv("RECEPTIONIST_CRM_WEAK_KEY"))
	crm := &OpsCRM{MM: &marketingmanager.Service{Integrations: st}}
	c, err := crm.connect(ctx, org, "Test")
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path string, q url.Values, body any) json.RawMessage {
		t.Helper()
		res, err := c.Do(ctx, method, crmLeads+path, q, body, "")
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return res.Data
	}
	matching := func(phone string) (out []crmLead) {
		t.Helper()
		if err := json.Unmarshal(do(http.MethodGet, "", url.Values{"search": {phone}}, nil), &out); err != nil {
			t.Fatal(err)
		}
		return
	}
	sync := func(e Enquiry) string {
		t.Helper()
		_, id, err := crm.Sync(ctx, org, "Test", e)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if err := crm.Check(ctx, org, "Test"); err != nil {
		t.Fatal(err)
	}

	phone := num()
	e := enquiry("Sam Taylor", phone, "First call")
	id := sync(e)
	if again := sync(e); again != id {
		t.Errorf("the same call made another lead")
	}
	ls := matching(phone)
	if len(ls) != 1 || ls[0].Notes != "First call" || ls[0].Status != "new" {
		t.Fatalf("CRM has %+v", ls)
	}

	// The same create sent twice at the protocol level, as after a lost answer.
	lost := enquiry("Lost Answer", "", "Once")
	a, err1 := create(ctx, c, lost)
	b, err2 := create(ctx, c, lost)
	if err1 != nil || err2 != nil || a != b {
		t.Errorf("a repeated create: %q %v, %q %v", a, err1, b, err2)
	}
	if got := sync(lost); got != a {
		t.Errorf("no number, found by our mark: %q, want %q", got, a)
	}

	// A lead someone typed in, its number in their own style.
	typed := num()
	do(http.MethodPost, "", nil, map[string]any{"first_name": "Typed", "phone": "0" + typed[3:7] + " " + typed[7:], "notes": "Quoted £200"})
	second := enquiry("Typed", typed, "Rang about the quote")
	sync(second)
	sync(second)
	if ls = matching(typed); len(ls) != 1 || ls[0].Notes != "Quoted £200\n\nRang about the quote" {
		t.Errorf("an existing lead: %+v", ls)
	}

	// Lost leads are not reopened.
	do(http.MethodPost, "/"+id+"/stage", nil, map[string]any{"stage": "lost", "reason": "test"})
	n := enquiry("Sam Taylor", phone, "A new job")
	n.KnownTarget, n.KnownID = "test|"+ns, id
	if got := sync(n); got == id {
		t.Error("added to a lost lead")
	}

	if os.Getenv("RECEPTIONIST_CRM_WEAK_KEY") != "" {
		if err := crm.Check(ctx, org, "Weak"); err == nil || !strings.Contains(err.Error(), "manage") {
			t.Errorf("a key without manage: %v", err)
		}
		p := num()
		if _, _, err := crm.Sync(ctx, org, "Weak", enquiry("Weak", p, "x")); err == nil || len(matching(p)) != 0 {
			t.Errorf("a key without manage added a lead: %v", err)
		}
	}
	t.Logf("against %s at %s", ns, time.Now().Format(time.RFC3339))
}
