package gpuprice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
)

type integrations []model.Integration

func (i integrations) ListByOrg(context.Context, uuid.UUID) ([]model.Integration, error) {
	return i, nil
}

func connected(base, key, ns string) integrations {
	return integrations{{Provider: model.ProviderOpsAPI, Status: "active", BaseURL: base,
		Credentials: map[string]any{"api_key": key}, Config: map[string]any{"namespace_id": ns}}}
}

type memStore struct {
	Store
	saved []Run
	email string
}

func (m *memStore) SaveRun(_ context.Context, r *Run) error {
	m.saved = append(m.saved, *r)
	return nil
}
func (m *memStore) UserEmail(context.Context, uuid.UUID) (string, error) { return m.email, nil }

const reportJSON = `{"success":true,"data":{"margin_pct":10,"min_sources":2,
 "summary":{"products":3,"proposed":1,"unchanged":0,"needs_attention":1,"quote_only":1},
 "items":[
  {"product_uuid":"p1","name":"RTX PRO 6000 Max-Q","outcome":"propose","current_price_minor":1379900,"median_minor":1230309,"target_minor":1353400,
   "change_pct":-1.9,"reason":"Median of 2 retailers £12,303.09 + 10% = £13,534.00.","proposal_uuid":"c1","sources":[],"alerts":[],"impact":[]},
  {"product_uuid":"p2","name":"RTX 5090","outcome":"insufficient_data","current_price_minor":594900,"median_minor":null,"target_minor":null,
   "change_pct":null,"reason":"Price kept: only 0 usable market prices (2 needed).","proposal_uuid":null,"sources":[],
   "alerts":[{"code":"list_price_only","message":"m"}],"impact":[]},
  {"product_uuid":"p3","name":"L40S","outcome":"quote_only","current_price_minor":0,"reason":"","sources":[],"alerts":[],"impact":[]}]}}`

type call struct{ method, path, auth, ns, body string }

func fakeOpsAPI(t *testing.T, status int, body string) (*httptest.Server, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("X-Namespace-Id"), string(b)})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func serviceFor(srv *httptest.Server, org uuid.UUID) (*Service, *memStore) {
	st := &memStore{email: "asha@example.test"}
	return NewService(st, NewOpsAPI(connected(srv.URL, "test-key", "7")), map[uuid.UUID]bool{org: true}, zap.NewNop()), st
}

func TestLaunchAndScheduleOnlyPropose(t *testing.T) {
	org := uuid.New()
	srv, calls := fakeOpsAPI(t, 200, reportJSON)
	svc, st := serviceFor(srv, org)
	m := Module(svc)

	out, err := m.Launch(context.Background(), agentmodule.LaunchInput{OrgID: org, UserID: uuid.New(), Values: map[string]string{"mode": "propose"}})
	if err != nil || out.Status != "done" {
		t.Fatalf("launch: %+v, %v", out, err)
	}
	for _, want := range []string{"1 waiting for approval", "No shop price was changed", "£13,799 → £13,534", "RTX 5090: Price kept"} {
		if !strings.Contains(out.Description, want) {
			t.Errorf("report lacks %q:\n%s", want, out.Description)
		}
	}
	if strings.Contains(out.Description, "L40S") {
		t.Error("quote-only products clutter the report")
	}
	if _, err = m.RunScheduled(context.Background(), agentmodule.ScheduledInput{OrgID: org}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.RunScheduled(context.Background(), agentmodule.ScheduledInput{OrgID: org, Values: map[string]string{"mode": "look"}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST " + proposePath, "POST " + proposePath, "GET " + analysePath}
	for i, c := range *calls {
		if c.method+" "+c.path != want[i] || c.auth != "Bearer test-key" || c.ns != "7" {
			t.Errorf("call %d = %+v, want %s", i, c, want[i])
		}
	}
	if len(*calls) != 3 || len(st.saved) != 6 || st.saved[1].Status != "completed" || st.saved[3].Source != SourceSchedule || st.saved[5].Proposing {
		t.Errorf("%d calls, saved %+v", len(*calls), st.saved)
	}
}

func TestSwitchedOffAndNotConnected(t *testing.T) {
	org := uuid.New()
	srv, calls := fakeOpsAPI(t, 200, reportJSON)
	svc, st := serviceFor(srv, org)
	other := uuid.New()
	if _, err := svc.Run(context.Background(), RunRequest{OrgID: other}); err == nil || Module(svc).AvailableTo(other) {
		t.Error("ran for a workspace it is not switched on for")
	}
	if !Module(svc).AvailableTo(org) || Module(nil).AvailableTo(org) {
		t.Error("availability is wrong")
	}
	if len(*calls) != 0 || len(st.saved) != 0 {
		t.Error("something was called or saved")
	}
	svc.shop = NewOpsAPI(integrations{})
	run, err := svc.Run(context.Background(), RunRequest{OrgID: org})
	if !errors.Is(err, ErrNotConnected) || run.Status != "failed" || st.saved[len(st.saved)-1].Error == "" {
		t.Errorf("not connected: %+v, %v", run, err)
	}
}

func TestOpsAPIErrors(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"bad key":       {401, `{"error":"Invalid API key"}`, "API key"},
		"older OpsAPI":  {404, `{"error":"Not found"}`, "doesn't have GPU price proposals"},
		"not JSON":      {200, `<html>`, "could not be read"},
		"no data":       {200, `{"success":true}`, "could not be read"},
		"a proxy error": {502, `<html>`, "status 502"},
	} {
		srv, _ := fakeOpsAPI(t, c.status, c.body)
		if _, err := NewOpsAPI(connected(srv.URL, "k", "1")).Propose(context.Background(), uuid.New(), "x"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func web(svc *Service, org, user uuid.UUID, mayDecide bool) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), middleware.ContextKeyOrgID, org.String())
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, middleware.ContextKeyUserID, user.String())))
		})
	})
	NewHandler(svc).Routes(r, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !mayDecide {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	return r
}

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func TestDecisionsCarryThePersonAndNeedPermission(t *testing.T) {
	org, user, id := uuid.New(), uuid.New(), uuid.New()
	srv, calls := fakeOpsAPI(t, 200, `{"success":true,"data":{"uuid":"c1","status":"approved","cost_minor":900000,"details":{}}}`)
	svc, st := serviceFor(srv, org)
	if w := do(web(svc, org, user, false), "POST", "/changes/"+id.String()+"/approve", `{}`); w.Code != 403 || len(*calls) != 0 {
		t.Errorf("without permission: %d, %d calls", w.Code, len(*calls))
	}
	if w := do(web(svc, uuid.New(), user, true), "POST", "/changes/"+id.String()+"/approve", `{}`); w.Code != 404 || len(*calls) != 0 {
		t.Errorf("another workspace: %d", w.Code)
	}
	w := do(web(svc, org, user, true), "POST", "/changes/"+id.String()+"/approve", `{"note":" ok "}`)
	if w.Code != 200 || len(*calls) != 1 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "cost") {
		t.Error("what the GPU costs us reached the browser")
	}
	c := (*calls)[0]
	var body map[string]string
	_ = json.Unmarshal([]byte(c.body), &body)
	if c.path != changesPath+"/"+id.String()+"/approve" || body["decided_by"] != "asha@example.test" || body["note"] != "ok" {
		t.Errorf("sent %+v", c)
	}
	st.email = ""
	if w := do(web(svc, org, user, true), "POST", "/changes/"+id.String()+"/reject", `{}`); w.Code == 200 || len(*calls) != 1 {
		t.Error("an unnamed person could decide")
	}
	if w := do(web(svc, org, user, true), "POST", "/changes/not-an-id/approve", `{}`); w.Code != 400 {
		t.Errorf("bad id: %d", w.Code)
	}
}

func TestShopRefusalReachesThePerson(t *testing.T) {
	org := uuid.New()
	srv, _ := fakeOpsAPI(t, 409, `{"success":false,"code":"OUT_OF_DATE","error":"Not applied: the price has changed since this was proposed."}`)
	svc, _ := serviceFor(srv, org)
	w := do(web(svc, org, uuid.New(), true), "POST", "/changes/"+uuid.NewString()+"/approve", `{}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "the price has changed") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// Against a real Postgres: every migration twice, then the store.
func TestRepo(t *testing.T) {
	dsn := os.Getenv("PLATFORM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PLATFORM_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := "platform_test_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	c, _ := pgxpool.ParseConfig(dsn)
	c.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		a, err := pgxpool.New(ctx, dsn)
		if err == nil {
			_, _ = a.Exec(ctx, `DROP DATABASE `+name)
			a.Close()
		}
	})
	for range 2 {
		if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
			t.Fatal(err)
		}
	}
	org, other := uuid.New(), uuid.New()
	for _, o := range []uuid.UUID{org, other} {
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, $2, $2)`, o, o.String()); err != nil {
			t.Fatal(err)
		}
	}
	srv, _ := fakeOpsAPI(t, 200, reportJSON)
	repo := NewRepo(pool)
	svc := NewService(repo, NewOpsAPI(connected(srv.URL, "k", "7")), map[uuid.UUID]bool{org: true}, zap.NewNop())
	if last, err := repo.LatestRun(ctx, org); err != nil || last != nil {
		t.Fatalf("before any run: %+v, %v", last, err)
	}
	if _, err := svc.Run(ctx, RunRequest{OrgID: org, Source: SourceSchedule}); err != nil {
		t.Fatal(err)
	}
	svc.shop = NewOpsAPI(integrations{})
	if _, err := svc.Run(ctx, RunRequest{OrgID: org, Source: SourcePerson}); err == nil {
		t.Fatal("ran without a shop")
	}
	last, err := repo.LatestRun(ctx, org)
	if err != nil || last == nil || len(last.Report.Items) != 3 || last.Source != SourceSchedule {
		t.Fatalf("latest completed run: %+v, %v", last, err)
	}
	runs, err := repo.ListRuns(ctx, org, 10)
	if err != nil || len(runs) != 2 || runs[0].Status != "failed" || runs[0].Error == "" || runs[1].Report.Summary.Proposed != 1 {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
	pts, err := repo.History(ctx, org, "p2", 10)
	if err != nil || len(pts) != 1 || pts[0].CurrentMinor != 594900 || pts[0].MedianMinor != nil {
		t.Fatalf("history: %+v, %v", pts, err)
	}
	if runs, _ := repo.ListRuns(ctx, other, 10); len(runs) != 0 {
		t.Error("another workspace sees the runs")
	}
}

// Against a real OpsAPI: opsapi's lapis/spec/shop-gpu-price-e2e/run.sh with
// KEEP=1 leaves one up. GPU_PRICE_LIVE_OPSAPI is "url key namespace-id".
func TestLiveOpsAPI(t *testing.T) {
	f := strings.Fields(os.Getenv("GPU_PRICE_LIVE_OPSAPI"))
	if len(f) != 3 {
		t.Skip("GPU_PRICE_LIVE_OPSAPI not set")
	}
	ctx, org := context.Background(), uuid.New()
	shop := NewOpsAPI(connected(f[0], f[1], f[2]))
	looked, err := shop.Analyse(ctx, org)
	if err != nil || len(looked.Items) == 0 {
		t.Fatalf("analyse: %+v, %v", looked, err)
	}
	rep, err := shop.Propose(ctx, org, proposer)
	if err != nil || rep.Summary.Proposed == 0 {
		t.Fatalf("propose: %+v, %v", rep, err)
	}
	pending, err := shop.Changes(ctx, org, "pending", 50)
	if err != nil || len(pending) == 0 || len(pending[0].Details.Sources) == 0 {
		t.Fatalf("pending: %+v, %v", pending, err)
	}
	id := uuid.MustParse(pending[0].UUID)
	var refused *RefusedError
	if _, err = shop.Decide(ctx, org, id, true, "", ""); !errors.As(err, &refused) || refused.Code != "PERSON_REQUIRED" {
		t.Fatalf("the key alone could approve: %v", err)
	}
	done, err := shop.Decide(ctx, org, id, true, "asha@example.test", "live test")
	if err != nil || done.Status != "approved" || !strings.HasPrefix(*done.DecidedBy, "asha@example.test") {
		t.Fatalf("approve: %+v, %v", done, err)
	}
	after, err := shop.Analyse(ctx, org)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range after.Items {
		if it.ProductUUID == done.ProductUUID && it.CurrentPriceMinor != done.NewPriceMinor {
			t.Errorf("price is %d, approved %d", it.CurrentPriceMinor, done.NewPriceMinor)
		}
	}
}
