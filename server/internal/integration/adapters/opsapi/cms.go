// Package opsapi is a client for the opsapi CMS, the system that owns the
// public website's blog. JobShout writes articles; opsapi publishes them.
//
// Only the piece JobShout needs is implemented: creating a post. Posts are
// created as drafts, so nothing this client sends appears on a public site
// until someone approves it in the opsapi dashboard.
package opsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ErrUpdateForbidden is returned by SetPostStatus when the API key can create
// posts but not change them (missing cms:update). Callers that still have the
// article body can CreatePost with StatusPublished instead.
var ErrUpdateForbidden = errors.New("opsapi: cms update forbidden")

// ErrPostNotFound is returned by a post update when opsapi has no such post in
// the namespace — never created there, or deleted (opsapi soft-deletes, and a
// deleted post answers 404 like a missing one).
var ErrPostNotFound = errors.New("opsapi: post not found")

// IsUpdateForbidden reports whether err is (or wraps) ErrUpdateForbidden.
func IsUpdateForbidden(err error) bool {
	return errors.Is(err, ErrUpdateForbidden)
}

// DefaultTimeout bounds a single CMS call. A post body is a few tens of KB, so
// anything slower than this is a problem with the link, not the payload.
const DefaultTimeout = 30 * time.Second

// Post statuses accepted by opsapi's POST /api/v2/cms/posts.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"
	// StatusArchived takes a page (or post) out of public view without
	// deleting it. Used to unpublish.
	StatusArchived = "archived"
)

// Config is what the client needs to reach an opsapi deployment.
type Config struct {
	// BaseURL is the API root, e.g. https://opsapi.example.com — no trailing
	// slash and no /api/v2 suffix; both are added where needed.
	BaseURL string
	// APIKey is a namespace-scoped opsapi API key ("opsk_..."), minted via
	// opsapi's POST /api/v2/api-keys with scope {"cms":["create","update","read"]}.
	// create alone can file drafts and create-as-published; update is needed to
	// flip an existing draft live. It is a long-lived machine credential — no
	// refresh dance, no expiry to babysit.
	APIKey string
	// Namespace is the opsapi namespace slug that owns the posts. Sent as
	// X-Namespace-Slug; it must be the namespace the API key belongs to, or
	// opsapi refuses the request with a 403.
	Namespace string
	Timeout   time.Duration
}

// Complete reports whether enough is configured to talk to opsapi at all.
func (c Config) Complete() bool {
	return c.BaseURL != "" && c.APIKey != "" && c.Namespace != ""
}

// Client talks to opsapi's CMS endpoints.
type Client struct {
	cfg  Config
	http *http.Client
}

// NewClient builds a Client. Returns nil when the config is incomplete, so
// callers can hold a possibly-nil *Client and treat nil as "publishing is not
// configured" rather than carrying a separate flag.
func NewClient(cfg Config) *Client {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	// A key pasted into a secret store often arrives with a trailing newline,
	// which Go rejects as an invalid header value on every request. Trimmed
	// before Complete() so a whitespace-only key reads as "not configured".
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	if !cfg.Complete() {
		return nil
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	return &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.Timeout},
	}
}

// Namespace returns the namespace slug posts are written to, for logging and
// for telling a user where an article went.
func (c *Client) Namespace() string { return c.cfg.Namespace }

// BaseURL returns the configured API root.
func (c *Client) BaseURL() string { return c.cfg.BaseURL }

// CreatePostRequest is the body of POST /api/v2/cms/posts.
//
// Fields opsapi accepts but JobShout has no opinion on — category, scheduling,
// visibility — are left out so opsapi's defaults apply. FeaturedImageURL is
// set when the article has a cover, so the opsapi console Featured image field
// (and public CMS consumers) show the same picture JobShout generated.
type CreatePostRequest struct {
	Title            string   `json:"title"`
	Slug             string   `json:"slug,omitempty"`
	Excerpt          string   `json:"excerpt,omitempty"`
	ContentHTML      string   `json:"content_html"`
	Status           string   `json:"status"`
	AuthorName       string   `json:"author_name,omitempty"`
	FeaturedImageURL string   `json:"featured_image_url,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	// CategoryUUIDs files the post under existing categories; the first is
	// its primary category. Unknown uuids are ignored by opsapi, so callers
	// resolve names with ListCategories first.
	CategoryUUIDs  []string `json:"category_uuids,omitempty"`
	SEOTitle       string   `json:"seo_title,omitempty"`
	SEODescription string   `json:"seo_description,omitempty"`
	// PublishEmbeds publishes the post's draft calculators with it, when it
	// is created as published (needs forms update).
	PublishEmbeds bool `json:"publish_embeds,omitempty"`
}

// Post is the subset of opsapi's created-post row that JobShout stores. The
// UUID is what lets a user find the draft in the opsapi dashboard.
type Post struct {
	UUID   string `json:"uuid"`
	Title  string `json:"title"`
	Slug   string `json:"slug"`
	Status string `json:"status"`
}

// postEnvelope is opsapi's house response shape (see helper/cms-http.lua).
type postEnvelope struct {
	Success bool   `json:"success"`
	Data    Post   `json:"data"`
	Error   string `json:"error"`
}

// CreatePost creates one blog post and returns what opsapi stored.
//
// No status is retried: the API key either works or it doesn't. A 401 means
// the key was revoked or expired, and a 400/403 will say the same thing on a
// second attempt.
func (c *Client) CreatePost(ctx context.Context, req CreatePostRequest) (*Post, error) {
	if req.Status == "" {
		req.Status = StatusDraft
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("opsapi: encode post: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.cfg.BaseURL+"/api/v2/cms/posts", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("opsapi: build post request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("X-Namespace-Slug", c.cfg.Namespace)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("opsapi: create post %q: %w", req.Title, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, c.postError(resp, req.Title)
	}

	var env postEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode post response: %w", err)
	}
	if !env.Success {
		return nil, fmt.Errorf("opsapi: create post %q: %s", req.Title, env.Error)
	}
	return &env.Data, nil
}

// FindPost returns the namespace's post with this title and slug, or nil when
// there is none. The slug may carry the "-2" opsapi adds when one is taken.
// Needs the cms:read scope.
func (c *Client) FindPost(ctx context.Context, slug, title string) (*Post, error) {
	slug, title = strings.TrimSpace(slug), strings.TrimSpace(title)
	if slug == "" || title == "" {
		return nil, fmt.Errorf("opsapi: find post: slug and title are both needed")
	}
	q := url.Values{"search": {title}, "perPage": {"100"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/api/v2/cms/posts?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("opsapi: build post search: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Namespace-Slug", c.cfg.Namespace)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("opsapi: find post %q: %w", title, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("opsapi: find post %q failed (status %d): %s", title, resp.StatusCode, readBodySnippet(resp))
	}
	var env struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Error   string          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode post search: %w", err)
	}
	if !env.Success {
		return nil, fmt.Errorf("opsapi: find post %q: %s", title, env.Error)
	}
	// Lua encodes an empty list as {}.
	data := bytes.TrimSpace(env.Data)
	if string(data) == "{}" {
		return nil, nil
	}
	var posts []Post
	if err := json.Unmarshal(data, &posts); err != nil {
		return nil, fmt.Errorf("opsapi: decode post search: %w", err)
	}
	for i, p := range posts {
		suffix, ok := strings.CutPrefix(p.Slug, slug)
		if ok && strings.TrimSpace(p.Title) == title && (suffix == "" || slugCopy.MatchString(suffix)) {
			return &posts[i], nil
		}
	}
	return nil, nil
}

// slugCopy is what opsapi appends to a slug that is already taken.
var slugCopy = regexp.MustCompile(`^-\d+$`)

// SetPostStatus changes one post's status — used to take a draft live — via
// opsapi's PUT /api/v2/cms/posts/{uuid}, which applies only the fields sent.
// opsapi stamps published_at the first time a post goes live.
//
// The key needs the cms:update (or cms:manage) scope as well as cms:create; a
// key minted for drafting alone is refused with a 403 that says so.
func (c *Client) SetPostStatus(ctx context.Context, postUUID, status string) (*Post, error) {
	return c.patchPost(ctx, postUUID, map[string]string{"status": status})
}

// PublishPost takes a post live and sets its featured image in the same update,
// so a post can never become public without the picture its listing card and
// social previews show. Needs the cms:update scope, like SetPostStatus.
//
// A calculator in the post goes live with it (publish_embeds), which needs
// forms update too; opsapi ignores the flag on a post without one.
func (c *Client) PublishPost(ctx context.Context, postUUID, featuredImageURL string) (*Post, error) {
	featuredImageURL = strings.TrimSpace(featuredImageURL)
	if featuredImageURL == "" {
		return nil, fmt.Errorf("opsapi: publish post %s: no featured image", postUUID)
	}
	return c.putPost(ctx, postUUID, map[string]any{
		"status":             StatusPublished,
		"featured_image_url": featuredImageURL,
		"publish_embeds":     true,
	}, "set status to "+StatusPublished)
}

// UpdateFeaturedImage sets a post's featured_image_url — the listing / hero
// picture on public sites. Used when regenerating a cover for an article that
// is already filed in the CMS (create alone cannot rewrite an existing post).
func (c *Client) UpdateFeaturedImage(ctx context.Context, postUUID, imageURL string) (*Post, error) {
	imageURL = strings.TrimSpace(imageURL)
	if imageURL == "" {
		return nil, fmt.Errorf("opsapi: update featured image: empty url")
	}
	return c.patchPost(ctx, postUUID, map[string]string{"featured_image_url": imageURL})
}

// UpdatePostImages replaces a post's body and featured image: what a
// redrawn article changes.
func (c *Client) UpdatePostImages(ctx context.Context, postUUID, contentHTML, imageURL string) (*Post, error) {
	fields := map[string]string{"content_html": contentHTML}
	if imageURL = strings.TrimSpace(imageURL); imageURL != "" {
		fields["featured_image_url"] = imageURL
	}
	return c.patchPost(ctx, postUUID, fields)
}

// UpdatePostRequest is the body of PUT /api/v2/cms/posts/{uuid}: the fields
// CreatePostRequest sends, minus status and slug. opsapi applies only the
// fields present, so leaving those two out keeps whatever an editor set: a
// post already live stays live, at the URL it was published under.
type UpdatePostRequest struct {
	Title            string   `json:"title,omitempty"`
	Excerpt          string   `json:"excerpt,omitempty"`
	ContentHTML      string   `json:"content_html,omitempty"`
	AuthorName       string   `json:"author_name,omitempty"`
	FeaturedImageURL string   `json:"featured_image_url,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	CategoryUUIDs    []string `json:"category_uuids,omitempty"`
	SEOTitle         string   `json:"seo_title,omitempty"`
	SEODescription   string   `json:"seo_description,omitempty"`
}

// UpdatePost rewrites an existing post's content in place. A post opsapi no
// longer has (deleted in its dashboard) fails with ErrPostNotFound, so the
// caller can file it again instead. Needs the cms:update scope.
func (c *Client) UpdatePost(ctx context.Context, postUUID string, req UpdatePostRequest) (*Post, error) {
	return c.putPost(ctx, postUUID, req, "update")
}

// patchPost PUTs a partial field map to /api/v2/cms/posts/{uuid}.
func (c *Client) patchPost(ctx context.Context, postUUID string, fields map[string]string) (*Post, error) {
	action := "update"
	if _, ok := fields["status"]; ok && len(fields) == 1 {
		action = "set status to " + fields["status"]
	}
	return c.putPost(ctx, postUUID, fields, action)
}

// putPost sends PUT /api/v2/cms/posts/{uuid} with fields as the JSON body;
// action names the call in errors.
func (c *Client) putPost(ctx context.Context, postUUID string, fields any, action string) (*Post, error) {
	postUUID = strings.TrimSpace(postUUID)
	if postUUID == "" {
		return nil, fmt.Errorf("opsapi: update post: no post uuid")
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("opsapi: encode post update: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPut,
		c.cfg.BaseURL+"/api/v2/cms/posts/"+url.PathEscape(postUUID), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("opsapi: build post update request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("X-Namespace-Slug", c.cfg.Namespace)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("opsapi: update post %s: %w", postUUID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b := readBodySnippet(resp)
		if err := embedRefusal(resp.StatusCode, b); err != nil {
			return nil, fmt.Errorf("opsapi: %s on post %s: %w", action, postUUID, err)
		}
		switch resp.StatusCode {
		case http.StatusForbidden:
			return nil, fmt.Errorf(
				"%w: %s on post %s — the API key needs the cms:update scope "+
					"in namespace %q. Response: %s",
				ErrUpdateForbidden, action, postUUID, c.cfg.Namespace, b)
		case http.StatusNotFound:
			return nil, fmt.Errorf("%w: %s in namespace %q — was the draft deleted? Response: %s",
				ErrPostNotFound, postUUID, c.cfg.Namespace, b)
		default:
			return nil, fmt.Errorf("opsapi: %s on post %s failed (status %d): %s",
				action, postUUID, resp.StatusCode, b)
		}
	}
	var env postEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode post update response: %w", err)
	}
	if !env.Success {
		return nil, fmt.Errorf("opsapi: %s on post %s: %s", action, postUUID, env.Error)
	}
	return &env.Data, nil
}

// postError turns a rejection into something that names the likely cause.
// opsapi returns 403 for a key missing the cms scope, a key used against a
// namespace it does not belong to, and a namespace without the cms feature —
// different fixes, so the message points at all of them.
func (c *Client) postError(resp *http.Response, title string) error {
	body := readBodySnippet(resp)
	if err := embedRefusal(resp.StatusCode, body); err != nil {
		return fmt.Errorf("opsapi: create post %q: %w", title, err)
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf(
			"opsapi: create post %q rejected (401) — OPSAPI_API_KEY is invalid, revoked or expired. "+
				"Mint a new key via opsapi's POST /api/v2/api-keys. Response: %s", title, body)
	case http.StatusForbidden:
		return fmt.Errorf(
			"opsapi: create post %q forbidden (403) — the API key needs the cms:create scope, must belong to "+
				"namespace %q, and that namespace must have the cms feature enabled. Response: %s",
			title, c.cfg.Namespace, body)
	case http.StatusNotFound:
		return fmt.Errorf(
			"opsapi: namespace %q not found — check OPSAPI_NAMESPACE. Response: %s",
			c.cfg.Namespace, body)
	default:
		return fmt.Errorf("opsapi: create post %q failed (status %d): %s", title, resp.StatusCode, body)
	}
}

// readBodySnippet reads a bounded amount of an error body. opsapi can return an
// nginx HTML error page rather than JSON, and a whole one adds nothing a log
// reader needs.
func readBodySnippet(resp *http.Response) string {
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if err != nil || len(b) == 0 {
		return "(no body)"
	}
	return strings.TrimSpace(string(b))
}

// CreatePageRequest is the body of POST /api/v2/cms/pages. Pages, unlike
// posts, never appear in the blog listing, which is why the Marketing Email
// Writer files its emails here (Template "email").
type CreatePageRequest struct {
	Title            string `json:"title"`
	Slug             string `json:"slug,omitempty"`
	Excerpt          string `json:"excerpt,omitempty"`
	ContentHTML      string `json:"content_html"`
	FeaturedImageURL string `json:"featured_image_url,omitempty"`
	Status           string `json:"status"`
	Template         string `json:"template,omitempty"`
	// ShowInNav is a pointer so an explicit false is sent (the default for an
	// email is to stay out of the site navigation).
	ShowInNav      *bool  `json:"show_in_nav,omitempty"`
	SEOTitle       string `json:"seo_title,omitempty"`
	SEODescription string `json:"seo_description,omitempty"`
}

// Page is the subset of opsapi's CMS page row JobShout stores.
type Page struct {
	UUID     string `json:"uuid"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	Status   string `json:"status"`
	Template string `json:"template"`
}

// pageEnvelope is opsapi's house response shape for one page.
type pageEnvelope struct {
	Success bool   `json:"success"`
	Data    Page   `json:"data"`
	Error   string `json:"error"`
}

// CreatePage creates one CMS page and returns what opsapi stored. An empty
// status is filed as a draft.
func (c *Client) CreatePage(ctx context.Context, req CreatePageRequest) (*Page, error) {
	if req.Status == "" {
		req.Status = StatusDraft
	}
	resp, err := c.pageCall(ctx, http.MethodPost, "/api/v2/cms/pages", req)
	if err != nil {
		return nil, fmt.Errorf("opsapi: create page %q: %w", req.Title, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, c.pageError(resp, "create page "+strconvQuote(req.Title), "cms:create", "")
	}
	return decodePage(resp, "create page "+strconvQuote(req.Title))
}

// UpdatePage PUTs fields to /api/v2/cms/pages/{uuid}. fields is a full
// CreatePageRequest or a partial map (e.g. {"status": "archived"}); opsapi
// applies only what is sent.
//
// A key without cms:update is refused with a 403 that wraps ErrUpdateForbidden
// and names the scope, so a caller never silently creates a duplicate page.
func (c *Client) UpdatePage(ctx context.Context, pageUUID string, fields any) (*Page, error) {
	pageUUID = strings.TrimSpace(pageUUID)
	if pageUUID == "" {
		return nil, fmt.Errorf("opsapi: update page: no page uuid")
	}
	resp, err := c.pageCall(ctx, http.MethodPut, "/api/v2/cms/pages/"+url.PathEscape(pageUUID), fields)
	if err != nil {
		return nil, fmt.Errorf("opsapi: update page %s: %w", pageUUID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.pageError(resp, "update page "+pageUUID, "cms:update", pageUUID)
	}
	return decodePage(resp, "update page "+pageUUID)
}

// SetPageStatus changes only a page's status — archive to unpublish.
func (c *Client) SetPageStatus(ctx context.Context, pageUUID, status string) (*Page, error) {
	return c.UpdatePage(ctx, pageUUID, map[string]string{"status": status})
}

// FindPageBySlug looks a page up by exact slug, or returns nil when there is
// none. opsapi's list endpoint only offers a fuzzy search, so the result is
// filtered to an exact (case-insensitive) slug match.
func (c *Client) FindPageBySlug(ctx context.Context, slug string) (*Page, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, fmt.Errorf("opsapi: find page: empty slug")
	}
	resp, err := c.pageCall(ctx, http.MethodGet, "/api/v2/cms/pages?search="+url.QueryEscape(slug), nil)
	if err != nil {
		return nil, fmt.Errorf("opsapi: find page %q: %w", slug, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.pageError(resp, "find page "+strconvQuote(slug), "cms:read", "")
	}
	var env struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Items   json.RawMessage `json:"items"`
		Error   string          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode page list: %w", err)
	}
	if env.Error != "" && !env.Success {
		return nil, fmt.Errorf("opsapi: find page %q: %s", slug, env.Error)
	}
	pages := pagesFromList(env.Data)
	if len(pages) == 0 {
		pages = pagesFromList(env.Items)
	}
	for i := range pages {
		if strings.EqualFold(strings.TrimSpace(pages[i].Slug), slug) {
			return &pages[i], nil
		}
	}
	return nil, nil
}

// pagesFromList reads pages from a list payload: a bare array, or an object
// holding one under items, pages, rows or data.
func pagesFromList(raw json.RawMessage) []Page {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var arr []Page
	if raw[0] == '[' {
		if json.Unmarshal(raw, &arr) == nil {
			return arr
		}
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	for _, k := range []string{"items", "pages", "rows", "data"} {
		if v, ok := obj[k]; ok {
			if p := pagesFromList(v); len(p) > 0 {
				return p
			}
		}
	}
	return nil
}

func (c *Client) pageCall(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, rdr)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("X-Namespace-Slug", c.cfg.Namespace)
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(httpReq)
}

func decodePage(resp *http.Response, what string) (*Page, error) {
	var env pageEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode %s response: %w", what, err)
	}
	if !env.Success {
		return nil, fmt.Errorf("opsapi: %s: %s", what, env.Error)
	}
	return &env.Data, nil
}

// pageError turns a rejected page call into a message that names the cause.
// scope is the CMS scope the call needs; a 403 on an update wraps
// ErrUpdateForbidden so callers can tell it from other failures.
func (c *Client) pageError(resp *http.Response, what, scope, pageUUID string) error {
	body := readBodySnippet(resp)
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("opsapi: %s rejected (401) — the API key is invalid, revoked or expired. Response: %s", what, body)
	case http.StatusForbidden:
		err := fmt.Errorf("%s forbidden (403) — the API key needs the %s scope, must belong to namespace %q, "+
			"and that namespace must have the cms feature enabled. Response: %s", what, scope, c.cfg.Namespace, body)
		if scope == "cms:update" {
			return fmt.Errorf("%w: %s", ErrUpdateForbidden, err)
		}
		return fmt.Errorf("opsapi: %w", err)
	case http.StatusNotFound:
		if pageUUID != "" {
			return fmt.Errorf("opsapi: page %s not found in namespace %q — was it deleted? Response: %s", pageUUID, c.cfg.Namespace, body)
		}
		return fmt.Errorf("opsapi: %s: not found in namespace %q. Response: %s", what, c.cfg.Namespace, body)
	default:
		return fmt.Errorf("opsapi: %s failed (status %d): %s", what, resp.StatusCode, body)
	}
}

func strconvQuote(s string) string { return fmt.Sprintf("%q", s) }

// Category is one of a namespace's blog categories.
type Category struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// ListCategories returns the namespace's blog categories (cms:read).
func (c *Client) ListCategories(ctx context.Context) ([]Category, error) {
	resp, err := c.pageCall(ctx, http.MethodGet, "/api/v2/cms/categories", nil)
	if err != nil {
		return nil, fmt.Errorf("opsapi: list categories: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.pageError(resp, "list categories", "cms:read", "")
	}
	var env struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Error   string          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode category list: %w", err)
	}
	if !env.Success && env.Error != "" {
		return nil, fmt.Errorf("opsapi: list categories: %s", env.Error)
	}
	raw := bytes.TrimSpace(env.Data)
	if len(raw) > 0 && raw[0] == '{' {
		// A paged shape: {"items": [...]} or {"data": [...]}.
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) == nil {
			for _, k := range []string{"items", "categories", "rows", "data"} {
				if v, ok := obj[k]; ok {
					raw = v
					break
				}
			}
		}
	}
	var cats []Category
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &cats); err != nil {
			return nil, fmt.Errorf("opsapi: decode categories: %w", err)
		}
	}
	return cats, nil
}

// MaxMediaBytes is opsapi's upload limit for one image.
const MaxMediaBytes = 8 << 20

// ErrMediaNotConfigured is returned by UploadMedia when the opsapi deployment
// has no public image storage (CMS_PUBLIC_S3_*): uploads answer 503.
var ErrMediaNotConfigured = errors.New("opsapi: cms media storage not configured")

// Media is an image in opsapi's CMS media library.
type Media struct {
	UUID     string `json:"uuid"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
}

// UploadMedia adds one image to the website's media library via
// POST /api/v2/cms/media (needs cms:update) and returns its public URL.
// opsapi works out the type from the bytes (JPEG, PNG, WebP, GIF or SVG; an
// SVG with scripts is refused) and stores each upload as a new library item.
// title and alt are optional and shown in the dashboard's media library.
func (c *Client) UploadMedia(ctx context.Context, filename, contentType string, data []byte, title, alt string) (*Media, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("opsapi: upload media %q: empty file", filename)
	}
	if len(data) > MaxMediaBytes {
		return nil, fmt.Errorf("opsapi: upload media %q: %d bytes is over opsapi's %d byte limit", filename, len(data), MaxMediaBytes)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, fmt.Errorf("opsapi: upload media: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return nil, fmt.Errorf("opsapi: upload media: %w", err)
	}
	for k, v := range map[string]string{"title": title, "alt_text": alt} {
		if v = strings.TrimSpace(v); v != "" {
			if err := mw.WriteField(k, v); err != nil {
				return nil, fmt.Errorf("opsapi: upload media: %w", err)
			}
		}
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("opsapi: upload media: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+"/api/v2/cms/media", &body)
	if err != nil {
		return nil, fmt.Errorf("opsapi: build media request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Namespace-Slug", c.cfg.Namespace)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("opsapi: upload media %q: %w", filename, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
	case http.StatusServiceUnavailable:
		return nil, fmt.Errorf("%w in namespace %q: %s", ErrMediaNotConfigured, c.cfg.Namespace, readBodySnippet(resp))
	default:
		return nil, c.pageError(resp, "upload media "+strconvQuote(filename), "cms:update", "")
	}
	var env struct {
		Success bool   `json:"success"`
		Data    Media  `json:"data"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, fmt.Errorf("opsapi: decode media response: %w", err)
	}
	if strings.TrimSpace(env.Data.URL) == "" {
		return nil, fmt.Errorf("opsapi: upload media %q: no url in response: %s", filename, env.Error)
	}
	return &env.Data, nil
}
