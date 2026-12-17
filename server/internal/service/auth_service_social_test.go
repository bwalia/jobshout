package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/googleauth"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/socialauth"
)

type fakeSocial struct {
	name         string
	profile      socialauth.Profile
	err          error
	lastCallback socialauth.Callback
}

func (f *fakeSocial) Name() string { return f.name }
func (f *fakeSocial) RedirectURL() string {
	return "https://app.example/api/v1/auth/" + f.name + "/callback"
}
func (f *fakeSocial) AuthURL(state string) string { return "https://idp.example/auth?state=" + state }
func (f *fakeSocial) ProfileFromCallback(_ context.Context, cb socialauth.Callback) (socialauth.Profile, error) {
	f.lastCallback = cb
	return f.profile, f.err
}

type socialFixture struct {
	svc        AuthService
	users      *memUsers
	orgs       *memOrgs
	identities *memIdentities
	li         *fakeSocial
}

func newSocialFixture(t *testing.T) *socialFixture {
	t.Helper()
	f := &socialFixture{
		users:      newMemUsers(),
		orgs:       &memOrgs{},
		identities: &memIdentities{links: map[string]uuid.UUID{}},
		li: &fakeSocial{name: socialauth.LinkedIn, profile: socialauth.Profile{
			Subject: "li-1", Email: "ada@example.com", Name: "Ada Lovelace",
			Picture: "https://media.licdn.com/ada.jpg", EmailVerified: true,
		}},
	}
	f.svc = NewAuthService(f.users, &memTokens{}, f.orgs, nil, nil, testJWT(t), nil, googleauth.Config{},
		MobileAuth{Identities: f.identities, Social: map[string]socialauth.Provider{socialauth.LinkedIn: f.li}},
		zap.NewNop())
	return f
}

// start begins a LinkedIn sign-in and returns the stored state.
func (f *socialFixture) start(t *testing.T, intent, org string) string {
	t.Helper()
	before := map[string]bool{}
	for s := range f.users.states {
		before[s] = true
	}
	_, state, err := f.svc.StartSocial(context.Background(), socialauth.LinkedIn, intent, org)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.users.states[state]; !ok || before[state] {
		t.Fatal("returned state was not stored")
	}
	return state
}

func (f *socialFixture) signIn(t *testing.T, intent, org string) *model.AuthResponse {
	t.Helper()
	ctx := context.Background()
	ticket, _, err := f.svc.CompleteSocial(ctx, socialauth.LinkedIn, socialauth.Callback{State: f.start(t, intent, org), Code: "code"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.svc.ExchangeSignInTicket(ctx, ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestLinkedInSignupCreatesOwnerAndLinksIdentity(t *testing.T) {
	f := newSocialFixture(t)
	resp := f.signIn(t, "signup", "Analytical Engines")

	if resp.User.Email != "ada@example.com" || resp.User.Role != "admin" || resp.User.FullName != "Ada Lovelace" {
		t.Fatalf("user = %+v", resp.User)
	}
	if resp.User.AvatarURL == nil || *resp.User.AvatarURL != "https://media.licdn.com/ada.jpg" {
		t.Fatalf("avatar = %v", resp.User.AvatarURL)
	}
	if resp.AccessToken == "" {
		t.Fatal("no access token")
	}
	if got := f.identities.links["linkedin|li-1"]; got != resp.User.ID {
		t.Fatalf("identity linked to %s, want %s", got, resp.User.ID)
	}
	if _, ok := f.orgs.bySlug["analytical-engines"]; !ok {
		t.Fatalf("org from signup form not used: %v", f.orgs.bySlug)
	}

	// Returning user: found by subject even after their LinkedIn email changes.
	f.li.profile.Email = "ada@newjob.example"
	again := f.signIn(t, "login", "")
	if again.User.ID != resp.User.ID {
		t.Fatal("second sign-in made a new user")
	}
	if len(f.orgs.bySlug) != 1 {
		t.Fatalf("orgs = %d, want 1", len(f.orgs.bySlug))
	}
}

func TestLinkedInLinksExistingUserByEmail(t *testing.T) {
	f := newSocialFixture(t)
	mine := "https://jobshout.example/me.png"
	existing := &model.User{ID: uuid.New(), Email: "Ada@Example.com", Password: "hashed",
		FullName: "Ada L", Role: "member", AvatarURL: &mine}
	if err := f.users.Create(context.Background(), existing); err != nil {
		t.Fatal(err)
	}

	resp := f.signIn(t, "login", "")
	if resp.User.ID != existing.ID {
		t.Fatalf("signed in as %s, want existing %s", resp.User.ID, existing.ID)
	}
	if f.identities.links["linkedin|li-1"] != existing.ID {
		t.Fatal("identity not linked to the existing user")
	}
	if got := f.users.byID[existing.ID].AvatarURL; got == nil || *got != mine {
		t.Fatalf("existing avatar replaced: %v", got)
	}
	if f.users.byID[existing.ID].FullName != "Ada L" {
		t.Fatal("sign-in renamed an existing user")
	}
	if len(f.orgs.bySlug) != 0 {
		t.Fatal("linking created an org")
	}
}

func TestLinkedInUnverifiedEmailCannotLinkOrSignUp(t *testing.T) {
	f := newSocialFixture(t)
	existing := &model.User{ID: uuid.New(), Email: "ada@example.com", Password: "hashed", Role: "member"}
	if err := f.users.Create(context.Background(), existing); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"ada@example.com", "new@example.com", ""} {
		f.li.profile = socialauth.Profile{Subject: "li-x", Email: email, EmailVerified: false}
		_, intent, err := f.svc.CompleteSocial(context.Background(), socialauth.LinkedIn, socialauth.Callback{State: f.start(t, "signup", ""), Code: "code"})
		if !errors.Is(err, ErrSocialEmailNotVerified) {
			t.Fatalf("email %q: err = %v", email, err)
		}
		if intent != "signup" {
			t.Fatalf("intent = %q, want signup so the UI returns there", intent)
		}
	}
	if len(f.users.byID) != 1 || len(f.identities.links) != 0 {
		t.Fatal("unverified email created or linked an account")
	}
}

// A user already linked by subject still signs in while their LinkedIn email
// is unverified (e.g. just after changing it).
func TestLinkedSubjectSignsInWithUnverifiedEmail(t *testing.T) {
	f := newSocialFixture(t)
	first := f.signIn(t, "signup", "")
	f.li.profile.EmailVerified = false
	f.li.profile.Email = "ada@changing.example"
	if again := f.signIn(t, "login", ""); again.User.ID != first.User.ID {
		t.Fatal("linked user not found by subject")
	}
}

// If a concurrent sign-in linked the subject to another user first, the
// subject wins.
func TestLinkRaceReturnsLinkedUser(t *testing.T) {
	f := newSocialFixture(t)
	winner := &model.User{ID: uuid.New(), Email: "winner@example.com", Role: "admin"}
	loser := &model.User{ID: uuid.New(), Email: "ada@example.com", Role: "member"}
	for _, u := range []*model.User{winner, loser} {
		if err := f.users.Create(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}
	f.identities.raceTo = map[string]uuid.UUID{"linkedin|li-1": winner.ID}
	if got := f.signIn(t, "login", ""); got.User.ID != winner.ID {
		t.Fatalf("signed in as %s, want the linked user %s", got.User.ID, winner.ID)
	}
}

func TestSocialStateIsBoundToItsFlow(t *testing.T) {
	f := newSocialFixture(t)
	ctx := context.Background()

	// A Google (or Apple nonce) row must not complete a LinkedIn sign-in.
	for _, intent := range []string{"login", "signup", "apple", "native_login", "social:facebook:login"} {
		f.users.states["s-"+intent] = &model.GoogleOAuthState{State: "s-" + intent, Intent: intent,
			ExpiresAt: time.Now().Add(time.Minute)}
		if _, _, err := f.svc.CompleteSocial(ctx, socialauth.LinkedIn, socialauth.Callback{State: "s-" + intent, Code: "code"}); !errors.Is(err, ErrInvalidSocialState) {
			t.Fatalf("intent %q: err = %v, want ErrInvalidSocialState", intent, err)
		}
	}
	if _, _, err := f.svc.CompleteSocial(ctx, socialauth.LinkedIn, socialauth.Callback{State: "never-issued", Code: "code"}); !errors.Is(err, ErrInvalidSocialState) {
		t.Fatalf("unknown state: err = %v", err)
	}

	// State is single-use.
	state := f.start(t, "login", "")
	if _, _, err := f.svc.CompleteSocial(ctx, socialauth.LinkedIn, socialauth.Callback{State: state, Code: "code"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.CompleteSocial(ctx, socialauth.LinkedIn, socialauth.Callback{State: state, Code: "code"}); !errors.Is(err, ErrInvalidSocialState) {
		t.Fatalf("replayed state: err = %v", err)
	}
}

func TestSocialTicketIsOneTime(t *testing.T) {
	f := newSocialFixture(t)
	ctx := context.Background()
	ticket, _, err := f.svc.CompleteSocial(ctx, socialauth.LinkedIn, socialauth.Callback{State: f.start(t, "login", ""), Code: "code"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ExchangeSignInTicket(ctx, ticket, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ExchangeSignInTicket(ctx, ticket, nil); !errors.Is(err, ErrInvalidSignInTicket) {
		t.Fatalf("reused ticket: err = %v", err)
	}
}

func TestAbandonSocialKeepsSignupIntent(t *testing.T) {
	f := newSocialFixture(t)
	state := f.start(t, "signup", "")
	if got := f.svc.AbandonSocial(context.Background(), socialauth.LinkedIn, state); got != "signup" {
		t.Fatalf("intent = %q", got)
	}
	if _, ok := f.users.states[state]; ok {
		t.Fatal("abandoned state not consumed")
	}
}

func TestSocialNotConfigured(t *testing.T) {
	ctx := context.Background()
	// No provider, and a provider without the identities table, are both off.
	for name, m := range map[string]MobileAuth{
		"no provider":   {Identities: &memIdentities{links: map[string]uuid.UUID{}}},
		"no identities": {Social: map[string]socialauth.Provider{socialauth.LinkedIn: &fakeSocial{}}},
	} {
		svc := NewAuthService(newMemUsers(), &memTokens{}, &memOrgs{}, nil, nil, testJWT(t), nil, googleauth.Config{}, m, zap.NewNop())
		if svc.SocialEnabled(socialauth.LinkedIn) || svc.SignInProviders()[socialauth.LinkedIn] {
			t.Fatalf("%s: reported enabled", name)
		}
		if _, _, err := svc.StartSocial(ctx, socialauth.LinkedIn, "login", ""); !errors.Is(err, ErrSocialAuthNotConfigured) {
			t.Fatalf("%s: start err = %v", name, err)
		}
	}

	f := newSocialFixture(t)
	if !f.svc.SignInProviders()[socialauth.LinkedIn] {
		t.Fatal("configured provider reported off")
	}
	if _, _, err := f.svc.StartSocial(ctx, "myspace", "login", ""); !errors.Is(err, ErrSocialAuthNotConfigured) {
		t.Fatalf("unknown provider: err = %v", err)
	}
}

func TestGoogleRejectsOtherFlowsState(t *testing.T) {
	users := newMemUsers()
	svc := googleSvc(t, users, &memOrgs{}, &memTokens{}, &fakeGoogle{profile: googleauth.Profile{
		Sub: "g", Email: "a@example.com", EmailVerified: true}})
	for _, intent := range []string{"social:linkedin:login", "apple", ""} {
		users.states["s"] = &model.GoogleOAuthState{State: "s", Intent: intent, ExpiresAt: time.Now().Add(time.Minute)}
		if _, _, _, err := svc.CompleteGoogle(context.Background(), "s", "code"); !errors.Is(err, ErrInvalidGoogleState) {
			t.Fatalf("intent %q: err = %v", intent, err)
		}
	}
}

// Web Apple shares the "apple" identity key with native Sign in with Apple, so
// someone who signed in on iOS reaches the same account on the web.
func TestWebAppleReachesNativeAppleAccount(t *testing.T) {
	f := newSocialFixture(t)
	ios := &model.User{ID: uuid.New(), Email: "relay@privaterelay.appleid.com", Role: "admin"}
	if err := f.users.Create(context.Background(), ios); err != nil {
		t.Fatal(err)
	}
	f.identities.links["apple|apple-sub"] = ios.ID
	apple := &fakeSocial{name: socialauth.Apple, profile: socialauth.Profile{Subject: "apple-sub"}}
	svc := NewAuthService(f.users, &memTokens{}, f.orgs, nil, nil, testJWT(t), nil, googleauth.Config{},
		MobileAuth{Identities: f.identities, Social: map[string]socialauth.Provider{socialauth.Apple: apple}}, zap.NewNop())
	ctx := context.Background()
	_, state, err := svc.StartSocial(ctx, socialauth.Apple, "login", "")
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := svc.CompleteSocial(ctx, socialauth.Apple, socialauth.Callback{State: state, Code: "c", User: `{"name":{}}`})
	if err != nil {
		t.Fatal(err)
	}
	if apple.lastCallback.State != state || apple.lastCallback.User == "" {
		t.Fatalf("provider got %+v; it needs state (nonce) and user", apple.lastCallback)
	}
	resp, err := svc.ExchangeSignInTicket(ctx, ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.User.ID != ios.ID {
		t.Fatalf("web Apple signed in as %s, want the iOS account %s", resp.User.ID, ios.ID)
	}
	// A LinkedIn state cannot finish an Apple sign-in.
	_, liState, _ := f.svc.StartSocial(ctx, socialauth.LinkedIn, "login", "")
	if _, _, err := svc.CompleteSocial(ctx, socialauth.Apple, socialauth.Callback{State: liState, Code: "c"}); !errors.Is(err, ErrInvalidSocialState) {
		t.Fatalf("cross-provider state: err = %v", err)
	}
}
