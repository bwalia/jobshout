package opsapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

const testEmbed = `<div data-opsapi-form="https://forms.example.test/f/Ab12Cd34" data-title="Rent calculator"></div>`

// The forms calls send JSON with the key and workspace, and read opsapi's
// envelope: create, check, read and delete.
func TestForms_CreateEvaluateGetDelete(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer "+testKey || r.Header.Get("X-Namespace-Slug") != "acme" {
			t.Errorf("%s %s: missing key or workspace", r.Method, r.URL.Path)
		}
		var body map[string]any
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodDelete {
			if r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("%s %s: content type %q", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v2/forms":
			if r.URL.Query().Get("limit") != "1" {
				t.Errorf("forms check reads %q, want one form", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":[],"meta":{}}`))
		case "POST /api/v2/forms":
			if body["title"] != "Rent calculator" {
				t.Errorf("create body = %v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"success":true,"data":{"uuid":"f-1","public_id":"Ab12Cd34","title":"Rent calculator",` +
				`"status":"draft","embed_html":` + jsonString(testEmbed) + `}}`))
		case "POST /api/v2/forms/f-1/evaluate":
			answers, _ := body["answers"].(map[string]any)
			if answers["rent"] != 1000.0 {
				t.Errorf("evaluate answers = %v", body)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"values":{"rent":1000,"max_loan":170212.77},` +
				`"shown":["max_loan"],"texts":{"verdict":"You could borrow £170,213"},"errors":{}}}`))
		case "GET /api/v2/forms/f-1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"uuid":"f-1","public_id":"Ab12Cd34","status":"draft",` +
				`"embed_html":` + jsonString(testEmbed) + `}}`))
		case "DELETE /api/v2/forms/f-1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"deleted":true}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	ctx := context.Background()

	if err := c.CheckForms(ctx); err != nil {
		t.Fatal(err)
	}
	f, err := c.CreateForm(ctx, map[string]any{"title": "Rent calculator", "fields": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if f.UUID != "f-1" || f.PublicID != "Ab12Cd34" || f.EmbedHTML != testEmbed {
		t.Fatalf("form = %+v", f)
	}
	ev, err := c.EvaluateForm(ctx, "f-1", map[string]any{"rent": 1000})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Values["max_loan"] != 170212.77 || ev.Texts["verdict"] != "You could borrow £170,213" {
		t.Fatalf("evaluation = %+v", ev)
	}
	if got, err := c.GetForm(ctx, "f-1"); err != nil || got.EmbedHTML != testEmbed {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if err := c.DeleteForm(ctx, "f-1"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 5 {
		t.Fatalf("calls = %v", calls)
	}
}

// A key without forms, or a website without the module, is ErrFormsUnavailable
// (the writer skips the calculator); a form opsapi refuses carries opsapi's own
// words, which name the field to fix.
func TestForms_Refusals(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		unavailable bool
		want        string
	}{
		{"no forms scope", http.StatusForbidden, `{"success":false,"error":"Permission denied"}`, true, "forms read, create and update"},
		{"no forms module", http.StatusNotFound, `{"error":"not found"}`, true, "forms read, create and update"},
		{"form gone", http.StatusNotFound, `{"success":false,"error":"Form not found"}`, false, "no longer on the website"},
		{"bad form", http.StatusUnprocessableEntity,
			`{"success":false,"error":"field 'rate': a slider needs validation.min and validation.max"}`, false,
			"field 'rate': a slider needs validation.min and validation.max"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := newTestClient(t, srv.URL).CreateForm(context.Background(), map[string]any{"title": "x"})
			if err == nil {
				t.Fatal("want an error")
			}
			if errors.Is(err, ErrFormsUnavailable) != tc.unavailable {
				t.Errorf("ErrFormsUnavailable = %v, want %v (%v)", !tc.unavailable, tc.unavailable, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
			if err := newTestClient(t, srv.URL).CheckForms(context.Background()); tc.unavailable && !errors.Is(err, ErrFormsUnavailable) {
				t.Errorf("CheckForms = %v, want ErrFormsUnavailable", err)
			}
		})
	}
}

// A post going live publishes its draft calculator with it.
func TestPublishPost_PublishesItsCalculator(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"success":true,"data":{"uuid":"p-1","status":"published"}}`))
	}))
	defer srv.Close()
	if _, err := newTestClient(t, srv.URL).PublishPost(context.Background(), "p-1", "https://jobshout.test/a.png"); err != nil {
		t.Fatal(err)
	}
	if got["publish_embeds"] != true || got["status"] != StatusPublished {
		t.Fatalf("body = %v", got)
	}
}

// The refusals only a post with a calculator gets say what to do in plain
// words, with no status code or raw JSON, and none is "cannot update posts":
// that would send Publish live down the create-as-published path, which fails
// the same way.
func TestPublishPost_CalculatorRefusals(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		is     error
		want   string
	}{
		{"calculator closed", http.StatusUnprocessableEntity,
			`{"success":false,"code":"EMBED_NOT_READY","error":"This post has a tool that isn't live yet: \"Rent calculator\". ` +
				`Open it again in Forms, or save the post as a draft.","data":{"embeds":[]}}`,
			ErrEmbedNotReady, "Open it again in Forms"},
		{"calculator deleted", http.StatusBadRequest,
			`{"success":false,"code":"EMBED_INVALID","error":"This post embeds the form \"Rent calculator\", which was deleted. Take it out."}`,
			ErrEmbedInvalid, `This post embeds the form "Rent calculator", which was deleted. Take it out.`},
		{"key cannot publish forms", http.StatusForbidden,
			`{"success":false,"code":"FORMS_PERMISSION","error":"Publishing the post's forms needs permission to edit forms."}`,
			ErrFormsPermission, "forms read, create and update"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			_, err := c.PublishPost(context.Background(), "p-1", "https://jobshout.test/a.png")
			code := strconv.Itoa(tc.status)
			if !errors.Is(err, tc.is) || IsUpdateForbidden(err) || !strings.Contains(err.Error(), tc.want) ||
				strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "{") {
				t.Fatalf("PublishPost error = %v", err)
			}
			_, err = c.CreatePost(context.Background(), CreatePostRequest{Title: "T", Status: StatusPublished, PublishEmbeds: true})
			if !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.want) ||
				strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "{") {
				t.Fatalf("CreatePost error = %v", err)
			}
		})
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Capabilities, the forms list and copying a form. An OpsAPI from before
// capabilities reads "capabilities" as a form's id and says "Form not found":
// that is an older server (nil, nil), never an error. Kind and template come
// from the form's own fields (null on a form without a kind).
func TestForms_CapabilitiesListAndCopy(t *testing.T) {
	older := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v2/forms/capabilities":
			if older {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"success":false,"error":"Form not found"}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"version":1,"field_types":["number","nps"],` +
				`"kinds":["lead","poll"],"features":{"kind":true,"public_results":true}}}`))
		case "GET /api/v2/forms":
			if q := r.URL.Query(); q.Get("status") != "published" || q.Get("limit") != "100" {
				t.Errorf("list query = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":[{"uuid":"f-1","title":"Book a call","kind":"lead",` +
				`"template":true},{"uuid":"f-2","title":"Old form","kind":null}]}`))
		case "POST /api/v2/forms/f-1/duplicate":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"success":true,"data":{"uuid":"f-3","title":"Copy of Book a call","status":"draft"}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	c := NewClient(Config{BaseURL: srv.URL, APIKey: testKey, Namespace: "acme"})
	ctx := context.Background()

	if caps, err := c.Capabilities(ctx); caps != nil || err != nil {
		t.Fatalf("older OpsAPI: caps = %+v, err = %v; want nil, nil", caps, err)
	}
	var none *FormCapabilities
	if none.Has("kind") {
		t.Error("an older OpsAPI has no features")
	}
	older = false
	caps, err := c.Capabilities(ctx)
	if err != nil || !caps.Has("kind") || !caps.Has("public_results") || caps.Has("template") || len(caps.FieldTypes) != 2 {
		t.Fatalf("caps = %+v, err = %v", caps, err)
	}

	forms, err := c.ListForms(ctx, url.Values{"status": {"published"}}, 0)
	if err != nil || len(forms) != 2 {
		t.Fatalf("ListForms = %+v, %v", forms, err)
	}
	if forms[0].Kind != "lead" || !forms[0].Template || forms[1].Kind != "" || forms[1].Template {
		t.Errorf("kinds and templates = %+v", forms)
	}

	copied, err := c.DuplicateForm(ctx, "f-1")
	if err != nil || copied.UUID != "f-3" {
		t.Fatalf("DuplicateForm = %+v, %v", copied, err)
	}
}
