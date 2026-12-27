package phone

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
)

// History is private to the two people, and viewers and other workspaces are
// not in the list of people. PLATFORM_TEST_DATABASE_URL must be able to create
// databases.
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
	defer pool.Close()
	for range 2 { // they replay on every boot
		if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
			t.Fatal(err)
		}
	}
	org := func() (id uuid.UUID) {
		id = uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, $2, $2)`, id, id.String()); err != nil {
			t.Fatal(err)
		}
		return id
	}
	user := func(org uuid.UUID, name, perm string) (id uuid.UUID) {
		id = uuid.New()
		role := uuid.New()
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO users (id, email, password, full_name, org_id) VALUES ($1, $2, '', $3, $4)`, []any{id, id.String() + "@test.example", name, org}},
			{`INSERT INTO roles (id, org_id, name, permissions) VALUES ($1, $2, $3, $4)`, []any{role, org, role.String(), []string{perm}}},
			{`INSERT INTO user_roles (user_id, role_id, org_id) VALUES ($1, $2, $3)`, []any{id, role, org}},
		} {
			if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	ours, theirs := org(), org()
	a, b, viewer, alien := user(ours, "Asha", Permission), user(ours, "Ben", Permission), user(ours, "Vic", "agents:read"), user(theirs, "Zed", Permission)
	other := user(ours, "Cal", Permission)
	r := NewRepo(pool)

	people, err := r.People(ctx, ours, nil)
	if err != nil || len(people) != 3 || people[0].ID != a || people[1].ID != b {
		t.Fatalf("%v %v", people, err)
	}
	for _, no := range []uuid.UUID{viewer, alien} {
		if p, err := r.People(ctx, ours, &no); err != nil || len(p) != 0 {
			t.Errorf("%v %v", p, err)
		}
	}

	id, now := uuid.New(), time.Now()
	for _, err := range []error{
		r.Start(ctx, id, ours, a, b, nil, true),
		r.Finish(ctx, id, statusMissed, reasonNoAnswer, nil, now),
		r.Answer(ctx, id, now), // late: must not reopen it
		r.ToAI(ctx, ours, a, id),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if r.ToAI(ctx, ours, b, id) != ErrNotFound || r.ToAI(ctx, theirs, a, id) != ErrNotFound {
		t.Error("someone else changed the call")
	}
	mine, _ := r.History(ctx, ours, a)
	if len(mine) != 1 || !mine[0].Outgoing || mine[0].With.Name != "Ben" || mine[0].Status != statusMissed || !mine[0].AI || !mine[0].FromAI {
		t.Fatalf("%+v", mine)
	}
	if in, _ := r.History(ctx, ours, b); len(in) != 1 || in[0].Outgoing {
		t.Fatalf("%+v", in)
	}
	for _, who := range [][2]uuid.UUID{{ours, other}, {theirs, alien}, {theirs, a}} {
		if h, err := r.History(ctx, who[0], who[1]); err != nil || len(h) != 0 {
			t.Errorf("sees %+v %v", h, err)
		}
	}

	biz := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO receptionist_businesses (id, org_id, name) VALUES ($1, $2, 'One')`, biz, ours); err != nil {
		t.Fatal(err)
	}
	if err := r.Start(ctx, uuid.New(), ours, uuid.New(), other, &guest{name: "Gail", business: biz}, true); err != nil {
		t.Fatal(err)
	}
	if h, err := r.History(ctx, ours, other); err != nil || len(h) != 1 || h[0].Outgoing || h[0].With.Name != "Gail" || !h[0].With.Guest {
		t.Errorf("%+v %v", h, err)
	}

	open := uuid.New()
	_ = r.Start(ctx, open, ours, a, b, nil, false)
	if err := r.CloseLost(ctx); err != nil {
		t.Fatal(err)
	}
	if h, _ := r.History(ctx, ours, a); h[0].ID != open || h[0].EndedAt == nil {
		t.Fatalf("%+v", h[0])
	}
}
