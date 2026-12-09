package opsapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Forms are the calculators the writer builds into posts (writer_interactive).
// One is created as a draft in the website's workspace, checked against worked
// examples on the server (evaluate), and goes live with its post
// (publish_embeds). The key needs forms read, create and update: the
// dashboard's "Interactive website content" preset. Delete is optional; it
// only tidies away a calculator that failed its checks.

// ErrFormsUnavailable is returned when the website's key may not use forms
// (no forms scope) or the website has no forms module.
var ErrFormsUnavailable = errors.New("opsapi: forms are not available with this key")

// ErrEmbedNotReady is returned when a post with a calculator cannot go live
// because a calculator in it is closed or archived on the website.
var ErrEmbedNotReady = errors.New("opsapi: the post's calculator is not live")

// ErrEmbedInvalid is returned when a post's calculator was deleted on the
// website, or its link uses an address the form does not.
var ErrEmbedInvalid = errors.New("opsapi: the post's calculator is not on the website")

// errFormNotFound is OpsAPI's "Form not found": the form was deleted, or (for
// capabilities) the server is older than the route.
var errFormNotFound = errors.New("the form is no longer on the website")

// ErrFormsPermission is returned when a post with a draft calculator cannot
// go live because the key may write posts but not publish forms.
var ErrFormsPermission = errors.New("opsapi: the key cannot publish the post's calculator")

// Form is the part of an opsapi form JobShout keeps.
type Form struct {
	UUID     string `json:"uuid"`
	PublicID string `json:"public_id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	// EmbedHTML is the placeholder a post holds where the form goes. Empty
	// when the OpsAPI deployment has no public origin for forms.
	EmbedHTML string `json:"embed_html"`
	// Kind is the form's block kind (settings.kind), "" when it has none or
	// the OpsAPI is older than kinds.
	Kind string `json:"kind"`
	// Template marks a form kept as a starting point (settings.template): a
	// post gets a copy of it, never the form itself.
	Template bool `json:"template"`
}

// FormCapabilities is what the website's OpsAPI forms can do beyond release
// 1.0.561 (GET /api/v2/forms/capabilities). Nil is an older OpsAPI: the
// 1.0.561 field types and none of the features.
type FormCapabilities struct {
	FieldTypes []string        `json:"field_types"`
	Kinds      []string        `json:"kinds"`
	Features   map[string]bool `json:"features"`
}

// Has reports whether the website's OpsAPI has a feature ("kind", "chart",
// "public_results" …). False on an older OpsAPI.
func (c *FormCapabilities) Has(feature string) bool {
	return c != nil && c.Features[feature]
}

// Evaluation is what a form shows for some answers: every value by key (a key
// that is absent has no value), each shown result's sentence, and input
// problems by key.
type Evaluation struct {
	Values map[string]any    `json:"values"`
	Texts  map[string]string `json:"texts"`
	Errors map[string]string `json:"errors"`
}

// CheckForms is nil when the key may read the website's forms: one cheap read,
// so a run finds a key without forms before it designs a calculator.
func (c *Client) CheckForms(ctx context.Context) error {
	return c.formCall(ctx, http.MethodGet, "/api/v2/forms?limit=1", nil, nil, "list forms")
}

// Capabilities reads what the website's forms can do. An OpsAPI from before
// capabilities existed answers 404 (it reads "capabilities" as a form's id):
// that is nil, nil, never an error, and such a server must not be sent
// settings.kind or settings.template.
func (c *Client) Capabilities(ctx context.Context) (*FormCapabilities, error) {
	var caps FormCapabilities
	err := c.formCall(ctx, http.MethodGet, "/api/v2/forms/capabilities", nil, &caps, "read form capabilities")
	if errors.Is(err, errFormNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &caps, nil
}

// ListForms reads the website's forms, newest first, up to limit (at most
// 100). query narrows them: status=published, template=1, kind=lead.
func (c *Client) ListForms(ctx context.Context, query url.Values, limit int) ([]Form, error) {
	if limit < 1 || limit > 100 {
		limit = 100
	}
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", fmt.Sprint(limit))
	var forms []Form
	if err := c.formCall(ctx, http.MethodGet, "/api/v2/forms?"+q.Encode(), nil, &forms, "list forms"); err != nil {
		return nil, err
	}
	return forms, nil
}

// DuplicateForm copies a form as a new draft ("Copy of …"), the way a post
// gets its own copy of a template.
func (c *Client) DuplicateForm(ctx context.Context, formUUID string) (*Form, error) {
	var f Form
	if err := c.formCall(ctx, http.MethodPost, formPath(formUUID)+"/duplicate", nil, &f, "copy form"); err != nil {
		return nil, err
	}
	return &f, nil
}

// CreateForm creates a draft form: body is {title, description, fields,
// settings}. A form that does not add up is refused with a message naming the
// field.
func (c *Client) CreateForm(ctx context.Context, body map[string]any) (*Form, error) {
	var f Form
	if err := c.formCall(ctx, http.MethodPost, "/api/v2/forms", body, &f, "create form"); err != nil {
		return nil, err
	}
	return &f, nil
}

// UpdateForm changes a form's draft: only what body names changes; fields
// replaces the whole list, and a setting set to null is removed.
func (c *Client) UpdateForm(ctx context.Context, formUUID string, body map[string]any) (*Form, error) {
	var f Form
	if err := c.formCall(ctx, http.MethodPut, formPath(formUUID), body, &f, "update form"); err != nil {
		return nil, err
	}
	return &f, nil
}

// GetForm reads one form.
func (c *Client) GetForm(ctx context.Context, formUUID string) (*Form, error) {
	var f Form
	if err := c.formCall(ctx, http.MethodGet, formPath(formUUID), nil, &f, "read form"); err != nil {
		return nil, err
	}
	return &f, nil
}

// EvaluateForm works out what the form's draft shows for answers, on the
// server; nothing is saved. Inputs left out take their defaults.
func (c *Client) EvaluateForm(ctx context.Context, formUUID string, answers map[string]any) (*Evaluation, error) {
	if answers == nil {
		answers = map[string]any{}
	}
	var ev Evaluation
	err := c.formCall(ctx, http.MethodPost, formPath(formUUID)+"/evaluate",
		map[string]any{"answers": answers}, &ev, "check form")
	if err != nil {
		return nil, err
	}
	return &ev, nil
}

// DeleteForm deletes a form. Needs forms delete, which the "Interactive
// website content" preset does not give.
func (c *Client) DeleteForm(ctx context.Context, formUUID string) error {
	return c.formCall(ctx, http.MethodDelete, formPath(formUUID), nil, nil, "delete form")
}

func formPath(formUUID string) string {
	return "/api/v2/forms/" + url.PathEscape(strings.TrimSpace(formUUID))
}

// formCall sends one forms request and decodes the envelope's data into out.
// The error carries opsapi's own words, which name the field a form got wrong.
func (c *Client) formCall(ctx context.Context, method, path string, body, out any, what string) error {
	resp, err := c.pageCall(ctx, method, path, body)
	if err != nil {
		return fmt.Errorf("opsapi: %s: %w", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		snippet := readBodySnippet(resp)
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return fmt.Errorf("opsapi: %s: the website's API key is invalid, revoked or expired", what)
		case http.StatusForbidden, http.StatusNotFound:
			if resp.StatusCode == http.StatusNotFound && strings.Contains(snippet, "Form not found") {
				return fmt.Errorf("opsapi: %s: %w", what, errFormNotFound)
			}
			return fmt.Errorf("%w: %s: the website's key needs forms read, create and update "+
				"(the \"Interactive website content\" preset) in workspace %q", ErrFormsUnavailable, what, c.cfg.Namespace)
		}
		return fmt.Errorf("opsapi: %s: %s", what, errorText(snippet))
	}
	var env struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Error   string          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("opsapi: decode %s response: %w", what, err)
	}
	if !env.Success {
		return fmt.Errorf("opsapi: %s: %s", what, env.Error)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("opsapi: decode %s response: %w", what, err)
	}
	return nil
}

// errorText is the error message in an opsapi error body, or the body itself.
func errorText(body string) string {
	var env struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(body), &env) == nil && strings.TrimSpace(env.Error) != "" {
		return env.Error
	}
	return body
}

// embedRefusal reads the refusals only a post with a calculator gets: 422
// EMBED_NOT_READY (a calculator in it is closed or archived), 400
// EMBED_INVALID (it was deleted, or its link is not the form's) and 403
// FORMS_PERMISSION (the key may write posts but not publish forms). The error
// carries opsapi's own words, never the status or the raw body. Nil for
// anything else, so the caller's own handling applies.
func embedRefusal(status int, body string) error {
	var env struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &env)
	switch {
	case status == http.StatusUnprocessableEntity && env.Code == "EMBED_NOT_READY":
		return fmt.Errorf("%w: %s", ErrEmbedNotReady, env.Error)
	case status == http.StatusBadRequest && env.Code == "EMBED_INVALID":
		return fmt.Errorf("%w: %s", ErrEmbedInvalid, env.Error)
	case status == http.StatusForbidden && env.Code == "FORMS_PERMISSION":
		return fmt.Errorf("%w: give the website's key forms read, create and update, "+
			"or publish the post and its calculator together in the website's dashboard", ErrFormsPermission)
	}
	return nil
}
