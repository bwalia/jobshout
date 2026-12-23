package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

type orgRepoStub struct {
	repository.OrganizationRepository
	orgs    map[uuid.UUID]*model.Organization
	renamed bool
	charted bool
}

func (s *orgRepoStub) FindByID(_ context.Context, id uuid.UUID) (*model.Organization, error) {
	return s.orgs[id], nil
}
func (s *orgRepoStub) Update(context.Context, *model.Organization) error { s.renamed = true; return nil }
func (s *orgRepoStub) UpdateChart(context.Context, uuid.UUID, []model.UpdateOrgChartEntry) error {
	s.charted = true
	return nil
}

// /organizations/{orgID} used to trust the URL: anyone signed in could read,
// rename or re-wire another organisation. Only your own org now, and only an
// owner or admin renames it.
func TestOrganizationRoutesOnlyYourOwnOrg(t *testing.T) {
	mine, theirs := uuid.New(), uuid.New()
	repo := &orgRepoStub{orgs: map[uuid.UUID]*model.Organization{
		mine:   {ID: mine, Name: "Mine"},
		theirs: {ID: theirs, Name: "Theirs"},
	}}
	h := NewOrganizationHandler(repo)
	r := chi.NewRouter()
	r.Route("/organizations/{orgID}", func(r chi.Router) {
		r.Get("/", h.GetByID)
		r.With(middleware.RequirePermission(adminsMay{}, model.PermOrgManage)).Put("/", h.Update) // as main mounts it
		r.Put("/chart", h.UpdateChart)
	})
	do := func(method, path, role, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		ctx := context.WithValue(req.Context(), middleware.ContextKeyOrgID, mine.String())
		ctx = context.WithValue(ctx, middleware.ContextKeyUserID, uuid.NewString())
		ctx = context.WithValue(ctx, middleware.ContextKeyRole, role)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req.WithContext(ctx))
		return rec.Code
	}
	other := "/organizations/" + theirs.String()
	own := "/organizations/" + mine.String()
	chart := `{"agents":[{"agent_id":"` + uuid.NewString() + `"}]}`

	if c := do("GET", other+"/", "owner", ""); c != http.StatusNotFound {
		t.Fatalf("read another org: %d", c)
	}
	if c := do("PUT", other+"/", "owner", `{"name":"Pwned"}`); c != http.StatusNotFound || repo.renamed {
		t.Fatalf("rename another org: %d renamed=%v", c, repo.renamed)
	}
	if c := do("PUT", other+"/chart", "owner", chart); c != http.StatusNotFound || repo.charted {
		t.Fatalf("re-wire another org's chart: %d", c)
	}
	if c := do("PUT", own+"/", "member", `{"name":"New"}`); c != http.StatusForbidden || repo.renamed {
		t.Fatalf("a member renaming: %d", c)
	}
	if c := do("GET", own+"/", "member", ""); c != http.StatusOK {
		t.Fatalf("read own org: %d", c)
	}
	if c := do("PUT", own+"/", "owner", `{"name":"New"}`); c != http.StatusOK || !repo.renamed {
		t.Fatalf("owner renaming: %d", c)
	}
	if c := do("PUT", own+"/chart", "member", chart); c != http.StatusOK || !repo.charted {
		t.Fatalf("own chart: %d", c)
	}
}

// adminsMay grants everything to the role "owner" in the request.
type adminsMay struct{}

func (adminsMay) UserHasPermission(ctx context.Context, _, _ uuid.UUID, _ string) (bool, error) {
	return middleware.GetRole(ctx) == "owner", nil
}
