package repository

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/secretbox"
)

func TestMCPSealRoundTrip(t *testing.T) {
	box, _ := secretbox.New("test passphrase")
	other, _ := secretbox.New("another passphrase")
	r := &mcpRepository{box: box}
	key := strings.Join([]string{"mcp", "live", "abc123"}, "_")

	for _, c := range []struct {
		name, url, auth string
		urlSealed       bool
	}{
		{"credential only", "https://h.test", "Bearer " + key, false},
		{"key in path", "https://h.test/s/" + key, "", true},
		{"key in query", "https://h.test?k=" + key, "Bearer " + key, true},
		{"password", "https://u:" + key + "@h.test", "", true},
		{"nothing secret", "https://h.test/", "", false},
	} {
		m := model.MCPServer{URL: c.url, AuthHeader: c.auth}
		address, credential, err := r.seal(&m)
		if err != nil || strings.Contains(address+credential, key) {
			t.Fatalf("%s: stored in plaintext: %s %s %v", c.name, address, credential, err)
		}
		if m.URL != c.url || m.AuthHeader != c.auth {
			t.Errorf("%s: sealing changed the caller's copy", c.name)
		}
		if secretbox.IsSealed(address) != c.urlSealed || secretbox.IsSealed(credential) != (c.auth != "") {
			t.Errorf("%s: sealed the wrong parts: %s %s", c.name, address, credential)
		}
		got := model.MCPServer{URL: address, AuthHeader: credential}
		r.open(&got)
		if got.URL != c.url || got.AuthHeader != c.auth {
			t.Errorf("%s: opened as %+v", c.name, got)
		}
		// Saved before encryption: reads as it is, with or without a key.
		for _, repo := range []*mcpRepository{r, {}} {
			old := model.MCPServer{URL: c.url, AuthHeader: c.auth}
			if repo.open(&old); old.URL != c.url || old.AuthHeader != c.auth {
				t.Errorf("%s: plaintext row reads as %+v", c.name, old)
			}
		}
		// No key, or the wrong one: still sealed, and written back unchanged.
		for _, repo := range []*mcpRepository{{}, {box: other}} {
			shut := model.MCPServer{URL: address, AuthHeader: credential}
			repo.open(&shut)
			a, b, err := repo.seal(&shut)
			if err != nil || a != address || b != credential {
				t.Errorf("%s: a server that can't decrypt damaged the row", c.name)
			}
		}
	}
}

func TestMCPRepoPG(t *testing.T) {
	pool := platformPG(t)
	ctx := context.Background()
	box, _ := secretbox.New("k")
	other, _ := secretbox.New("not k")
	sealed, plain, wrong := NewMCPRepository(pool, box), NewMCPRepository(pool, nil), NewMCPRepository(pool, other)
	org, _ := seedOrgAgent(t, pool)
	key := strings.ReplaceAll(uuid.NewString(), "-", "")
	address, credential := "https://h.test/s/"+key, "Bearer "+key

	raw := func(id uuid.UUID) (url, auth, row string) {
		t.Helper()
		var a *string
		if err := pool.QueryRow(ctx, `SELECT url, auth_header, m::text FROM mcp_servers m WHERE id=$1`, id).Scan(&url, &a, &row); err != nil {
			t.Fatal(err)
		}
		if a == nil {
			return url, "NULL", row
		}
		return url, *a, row
	}
	noPlaintext := func(id uuid.UUID) {
		t.Helper()
		if url, auth, row := raw(id); strings.Contains(row, key) || !secretbox.IsSealed(url) || !secretbox.IsSealed(auth) {
			t.Fatalf("plaintext in the database: %s", row)
		}
	}
	reads := func(repo MCPRepository, id uuid.UUID, wantURL, wantAuth string) *model.MCPServer {
		t.Helper()
		one, err := repo.FindByID(ctx, id)
		if err != nil || one == nil || one.URL != wantURL || one.AuthHeader != wantAuth {
			t.Fatalf("read %+v, %v", one, err)
		}
		list, err := repo.ListByOrg(ctx, org)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range list {
			if m.ID == id && (m.URL != wantURL || m.AuthHeader != wantAuth) {
				t.Fatalf("listed as %+v", m)
			}
		}
		return one
	}
	add := func(repo MCPRepository, url, auth string) uuid.UUID {
		t.Helper()
		m := &model.MCPServer{OrgID: org, Name: "n", URL: url, AuthHeader: auth, Enabled: true}
		if err := repo.Create(ctx, m); err != nil || m.URL != url || m.AuthHeader != auth {
			t.Fatalf("create: %+v %v", m, err)
		}
		return m.ID
	}

	// New ones are encrypted, and stay so when edited.
	id := add(sealed, address, credential)
	noPlaintext(id)
	m := reads(sealed, id, address, credential)
	m.Name = "renamed"
	if err := sealed.Update(ctx, m); err != nil {
		t.Fatal(err)
	}
	noPlaintext(id)
	reads(sealed, id, address, credential)

	// A server without the key, or with another, reads no secret and an edit
	// doesn't lose it.
	for _, repo := range []MCPRepository{plain, wrong} {
		url, auth, _ := raw(id)
		m := reads(repo, id, url, auth)
		if err := repo.Update(ctx, m); err != nil {
			t.Fatal(err)
		}
		reads(sealed, id, address, credential)
	}

	// Rows from before: readable, and encrypted on demand.
	old, open := add(plain, address, credential), add(plain, "https://h.test", "")
	if _, _, row := raw(old); !strings.Contains(row, key) {
		t.Fatal("the test row should start in plaintext")
	}
	reads(sealed, old, address, credential)
	if n, err := plain.SealExisting(ctx); n != 0 || err != nil {
		t.Fatalf("without a key: %d %v", n, err)
	}
	var before, after string
	const stamp = `SELECT updated_at::text FROM mcp_servers WHERE id=$1`
	_ = pool.QueryRow(ctx, stamp, old).Scan(&before)
	// Several replicas starting at once.
	for range 10 {
		add(plain, address, credential)
	}
	var wg sync.WaitGroup
	counts, errs := make([]int, 4), make([]error, 4)
	for i := range counts {
		wg.Go(func() { counts[i], errs[i] = sealed.SealExisting(ctx) })
	}
	wg.Wait()
	if total := counts[0] + counts[1] + counts[2] + counts[3]; total != 11 || fmt.Sprint(errs) != "[<nil> <nil> <nil> <nil>]" {
		t.Fatalf("encrypted %v of 11, %v", counts, errs)
	}
	_ = pool.QueryRow(ctx, stamp, old).Scan(&after)
	if before == "" || before != after {
		t.Errorf("updated_at moved: %s -> %s", before, after)
	}
	noPlaintext(old)
	reads(sealed, old, address, credential)
	reads(sealed, id, address, credential)
	if url, auth, _ := raw(open); url != "https://h.test" || auth != "NULL" {
		t.Errorf("nothing to encrypt, but stored %s %s", url, auth)
	}
	for _, repo := range []MCPRepository{sealed, wrong} {
		if n, err := repo.SealExisting(ctx); n != 0 || err != nil {
			t.Errorf("again: %d %v", n, err)
		}
	}
	reads(sealed, old, address, credential)
}
