package usage

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// Route describes what a request to one API route means to a user.
type Route struct {
	Feature      string
	Action       string
	ResourceType string
	// IDParam is the URL parameter holding the resource ID ("taskID").
	IDParam string
	// Skip: the action is recorded where it happens (a service), with more
	// detail than the request carries.
	Skip bool
}

// Routes maps "METHOD /pattern" (chi's pattern, without the /api/v1 prefix)
// to its meaning. A mutating route missing from here is still recorded, as
// a generic action named from its path (see generic), so no feature goes
// untracked; listing it here gives it a friendly name.
var Routes = map[string]Route{
	// Account
	"PATCH /auth/me":               {FeatureAccount, "profile_updated", "", "", false},
	"POST /auth/logout-all":        {FeatureAccount, "logout_all", "", "", false},
	"DELETE /devices/{deviceID}":   {FeatureAccount, "device_removed", "device", "deviceID", false},
	"PUT /devices/{deviceID}/push": {FeatureAccount, "push_settings_changed", "device", "deviceID", false},
	"POST /api-keys":               {FeatureAccount, "api_key_created", "api_key", "", false},
	"DELETE /api-keys/{keyID}":     {FeatureAccount, "api_key_revoked", "api_key", "keyID", false},
	"POST /uploads/avatar":         {FeatureAccount, "file_uploaded", "file", "", false},
	"POST /telegram/link-token":    {FeatureIntegration, "telegram_linked", "", "", false},
	"DELETE /telegram/unlink":      {FeatureIntegration, "telegram_unlinked", "", "", false},

	"POST /sso/callback": {FeatureAccount, "login", "", "", false},

	// Agents
	"POST /agents":                                {FeatureAgents, "agent_created", "agent", "", false},
	"PUT /agents/{agentID}":                       {FeatureAgents, "agent_updated", "agent", "agentID", false},
	"DELETE /agents/{agentID}":                    {FeatureAgents, "agent_deleted", "agent", "agentID", false},
	"PATCH /agents/{agentID}/status":              {FeatureAgents, "agent_status_changed", "agent", "agentID", false},
	"POST /agents/{agentID}/clone":                {FeatureAgents, "agent_cloned", "agent", "agentID", false},
	"POST /agents/import":                         {FeatureAgents, "agent_imported", "agent", "", false},
	"POST /agents/import/preview":                 {FeatureAgents, "agent_import_previewed", "", "", false},
	"POST /agents/{agentID}/import/undo":          {FeatureAgents, "agent_import_undone", "agent", "agentID", false},
	"GET /agents/{agentID}/export":                {FeatureAgents, "agent_exported", "agent", "agentID", false},
	"POST /agents/{agentID}/execute":              {FeatureAgents, "agent_executed", "agent", "agentID", false},
	"POST /agents/{agentID}/goals":                {FeatureAgents, "goal_added", "agent", "agentID", false},
	"POST /agents/{agentID}/knowledge":            {FeatureAgents, "knowledge_uploaded", "agent", "agentID", false},
	"PUT /agents/{agentID}/knowledge/{fileID}":    {FeatureAgents, "knowledge_updated", "agent", "agentID", false},
	"DELETE /agents/{agentID}/knowledge/{fileID}": {FeatureAgents, "knowledge_deleted", "agent", "agentID", false},
	"POST /agents/{agentID}/skills":               {FeatureAgents, "skill_added", "agent", "agentID", false},
	"DELETE /agents/{agentID}/skills/{skillID}":   {FeatureAgents, "skill_removed", "agent", "agentID", false},
	"POST /skills":                                {FeatureAgents, "skill_created", "skill", "", false},
	"PUT /skills/{skillID}":                       {FeatureAgents, "skill_updated", "skill", "skillID", false},
	"DELETE /skills/{skillID}":                    {FeatureAgents, "skill_deleted", "skill", "skillID", false},
	"POST /marketplace/{agentID}/import":          {FeatureAgents, "agent_imported", "agent", "agentID", false},
	"POST /multi-agent/jobs":                      {FeatureAgents, "multi_agent_run", "", "", false},

	// Tasks: launches and completions are recorded by the services.
	"POST /tasks/launch":                  {Skip: true},
	"POST /tasks":                         {FeatureTasks, "task_created", "task", "", false},
	"PUT /tasks/{taskID}":                 {FeatureTasks, "task_updated", "task", "taskID", false},
	"PATCH /tasks/{taskID}/transition":    {FeatureTasks, "task_moved", "task", "taskID", false},
	"PUT /tasks/{taskID}/position":        {FeatureTasks, "task_moved", "task", "taskID", false},
	"POST /tasks/{taskID}/comments":       {FeatureTasks, "task_commented", "task", "taskID", false},
	"POST /tasks/{taskID}/run":            {FeatureTasks, "task_run", "task", "taskID", false},
	"POST /tasks/{taskID}/pause":          {FeatureTasks, "task_paused", "task", "taskID", false},
	"POST /tasks/{taskID}/resume":         {FeatureTasks, "task_resumed", "task", "taskID", false},
	"POST /tasks/{taskID}/stop":           {FeatureTasks, "task_stopped", "task", "taskID", false},
	"DELETE /tasks/{taskID}":              {FeatureTasks, "task_deleted", "task", "taskID", false},
	"POST /jobs/{jobID}/pause":            {FeatureTasks, "task_paused", "job", "jobID", false},
	"POST /jobs/{jobID}/resume":           {FeatureTasks, "task_resumed", "job", "jobID", false},
	"POST /jobs/{jobID}/stop":             {FeatureTasks, "task_stopped", "job", "jobID", false},
	"POST /jobs/{jobID}/retry":            {FeatureTasks, "task_retried", "job", "jobID", false},
	"DELETE /jobs/{jobID}":                {FeatureTasks, "task_deleted", "job", "jobID", false},
	"POST /jobs/bulk":                     {Skip: true},
	"POST /jobs/clear-completed":          {Skip: true},
	"POST /approvals/{approvalID}/decide": {FeatureTasks, "approval_decided", "approval", "approvalID", false},
	"POST /projects":                      {FeatureProjects, "project_created", "project", "", false},
	"PUT /projects/{projectID}":           {FeatureProjects, "project_updated", "project", "projectID", false},
	"DELETE /projects/{projectID}":        {FeatureProjects, "project_deleted", "project", "projectID", false},
	"POST /sprints":                       {FeatureProjects, "sprint_created", "sprint", "", false},

	// Chat
	"POST /chat/sessions":                             {FeatureChat, "chat_started", "chat", "", false},
	"DELETE /chat/sessions/{sessionID}":               {FeatureChat, "chat_deleted", "chat", "sessionID", false},
	"POST /chat/sessions/{sessionID}/messages":        {FeatureChat, "chat_message", "chat", "sessionID", false},
	"POST /chat/sessions/{sessionID}/messages/stream": {FeatureChat, "chat_message", "chat", "sessionID", false},
	"POST /chat/route":                                {FeatureChat, "chat_routed", "chat", "", false},

	// Video Producer: generation is recorded by the video service.
	"POST /videos/runs/{runID}/cancel":  {FeatureVideo, "video_cancelled", "video", "runID", false},
	"POST /videos/runs/{runID}/share":   {FeatureVideo, "video_shared", "video", "runID", false},
	"POST /videos/runs/{runID}/unshare": {FeatureVideo, "video_unshared", "video", "runID", false},
	"GET /videos/runs/{runID}/download": {FeatureVideo, "video_downloaded", "video", "runID", false},

	// Article Writer
	"POST /blogs/generate":                              {FeatureArticles, "article_generated", "article", "", false},
	"POST /blogs/runs/{runID}/publish":                  {FeatureArticles, "article_published", "article", "runID", false},
	"POST /blogs/runs/{runID}/publish-insights":         {FeatureArticles, "article_published", "article", "runID", false},
	"POST /blogs/runs/{runID}/publish-live":             {FeatureArticles, "article_published", "article", "runID", false},
	"POST /blogs/runs/{runID}/retry":                    {FeatureArticles, "article_retried", "article", "runID", false},
	"POST /blogs/runs/{runID}/cancel":                   {FeatureArticles, "article_cancelled", "article", "runID", false},
	"DELETE /blogs/runs/{runID}":                        {FeatureArticles, "article_deleted", "article", "runID", false},
	"POST /blogs/articles/{articleID}/regenerate-cover": {FeatureArticles, "cover_regenerated", "article", "articleID", false},
	"POST /blogs/articles/{articleID}/redraw-images":    {FeatureArticles, "cover_regenerated", "article", "articleID", false},
	"POST /blogs/articles/{articleID}/resend":           {FeatureArticles, "article_resent", "article", "articleID", false},

	// Images
	"POST /images/generate": {FeatureImages, "image_generated", "image", "", false},
	"POST /images/upload":   {FeatureImages, "image_uploaded", "image", "", false},

	// Workflows & schedules
	"POST /workflows":                      {FeatureWorkflows, "workflow_created", "workflow", "", false},
	"PUT /workflows/{workflowID}":          {FeatureWorkflows, "workflow_updated", "workflow", "workflowID", false},
	"DELETE /workflows/{workflowID}":       {FeatureWorkflows, "workflow_deleted", "workflow", "workflowID", false},
	"POST /workflows/{workflowID}/execute": {FeatureWorkflows, "workflow_run", "workflow", "workflowID", false},
	"POST /scheduled-tasks":                {FeatureSchedules, "schedule_created", "schedule", "", false},
	"PUT /scheduled-tasks/{taskID}":        {FeatureSchedules, "schedule_updated", "schedule", "taskID", false},
	"DELETE /scheduled-tasks/{taskID}":     {FeatureSchedules, "schedule_deleted", "schedule", "taskID", false},
	"POST /scheduled-tasks/{taskID}/run":   {FeatureSchedules, "schedule_run", "schedule", "taskID", false},

	// Research, mail, marketing, social
	"POST /research":                        {FeatureResearch, "research_run", "", "", false},
	"POST /mail/sync":                       {FeatureMail, "inbox_synced", "", "", false},
	"POST /mail/threads/{id}/draft":         {FeatureMail, "email_drafted", "email", "id", false},
	"POST /mail/drafts/{id}/approve":        {FeatureMail, "email_sent", "email", "id", false},
	"POST /mail/drafts/{id}/reject":         {FeatureMail, "email_rejected", "email", "id", false},
	"POST /linkedin/posts/{postID}/publish": {FeatureSocial, "post_published", "post", "postID", false},
	"POST /linkedin/posts/{postID}/redraft": {FeatureSocial, "post_redrafted", "post", "postID", false},

	// Security & ops specialists
	"POST /pentest-runs":                     {FeatureSecurity, "pentest_started", "pentest", "", false},
	"GET /pentest-runs/{runID}/report.pdf":   {FeatureSecurity, "report_downloaded", "pentest", "runID", false},
	"POST /review-runs":                      {FeatureSecurity, "review_started", "review", "", false},
	"GET /waf-lab/runs/{runID}/report.pdf":   {FeatureSecurity, "report_downloaded", "waf_lab", "runID", false},
	"POST /courses/runs":                     {FeatureCourses, "course_started", "course", "", false},
	"GET /career/artifacts/{artifactID}/pdf": {FeatureCareer, "report_downloaded", "career", "artifactID", false},

	// Billing
	"POST /billing/checkout": {FeatureBilling, "checkout_started", "", "", false},
	"POST /billing/portal":   {FeatureBilling, "billing_portal", "", "", false},
}

// featureBySegment names the feature of an unlisted route by its first path
// segment.
var featureBySegment = map[string]string{
	"agents": FeatureAgents, "skills": FeatureAgents, "marketplace": FeatureAgents, "multi-agent": FeatureAgents,
	"tasks": FeatureTasks, "jobs": FeatureTasks, "approvals": FeatureTasks, "projects": FeatureProjects, "sprints": FeatureProjects,
	"chat": FeatureChat, "sessions": FeatureChat, "stream": FeatureChat,
	"videos": FeatureVideo, "blogs": FeatureArticles, "images": FeatureImages,
	"workflows": FeatureWorkflows, "scheduled-tasks": FeatureSchedules, "research": FeatureResearch,
	"mail": FeatureMail, "marketing-emails": FeatureMarketing, "linkedin": FeatureSocial, "facebook": FeatureSocial,
	"meta-leads": FeatureSocial, "career": FeatureCareer, "pentest-runs": FeatureSecurity, "review-runs": FeatureSecurity,
	"waf-lab": FeatureSecurity, "seo": FeatureSecurity, "secrets-rotation": FeatureSecurity, "linux-patch": FeatureSecurity,
	"ab-testing": FeatureSecurity, "courses": FeatureCourses, "credit-controller": FeatureFinance,
	"simpro-payments": FeatureFinance, "property-pa": FeatureAgents,
	"integrations": FeatureIntegration, "mcp": FeatureIntegration, "plugins": FeatureIntegration,
	"notifications": FeatureSettings, "webhook-endpoints": FeatureIntegration, "telegram": FeatureIntegration,
	"llm-providers": FeatureSettings, "llm-routing": FeatureSettings, "model-access": FeatureSettings,
	"organizations": FeatureSettings, "rbac": FeatureSettings, "governance": FeatureSettings,
	"pricing": FeatureSettings, "sso": FeatureSettings, "api-keys": FeatureAccount, "devices": FeatureAccount,
	"auth": FeatureAccount, "uploads": FeatureAccount, "billing": FeatureBilling, "admin": FeatureSettings,
}

// quietRoutes change nothing a user would call an action (reads done with
// POST, heartbeats, the dashboard's own export).
var quietRoutes = map[string]bool{
	// The model picker asks which models the org may use on every page that
	// shows one; recorded, it made "Settings" the most-used feature.
	"POST /model-access/check":        true,
	"POST /agents/{agentID}/estimate": true,
	"POST /agents/import/preview":     true,
	"POST /agents/select":             true,
	"POST /agents/scores/refresh":     true,
	"POST /chat/route":                true,
}

// Resolve returns what a request to pattern means, and whether to record it.
func Resolve(method, pattern string) (Route, bool) {
	pattern = strings.TrimPrefix(pattern, "/api/v1")
	pattern = strings.TrimSuffix(pattern, "/")
	if pattern == "" {
		pattern = "/"
	}
	key := method + " " + pattern
	if rt, ok := Routes[key]; ok {
		return rt, !rt.Skip
	}
	if quietRoutes[key] || !mutating(method) {
		return Route{}, false
	}
	return generic(method, pattern), true
}

func mutating(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// generic names an unlisted route from its method and path:
// "DELETE /integrations/{integrationID}" → Integrations, integration_deleted.
func generic(method, pattern string) Route {
	var words []string
	idParam := ""
	for _, seg := range strings.Split(strings.Trim(pattern, "/"), "/") {
		if strings.HasPrefix(seg, "{") {
			idParam = strings.Trim(seg, "{}")
			continue
		}
		words = append(words, strings.ReplaceAll(seg, "-", "_"))
	}
	feature := FeatureOther
	if len(words) > 0 {
		if f, ok := featureBySegment[strings.ReplaceAll(words[0], "_", "-")]; ok {
			feature = f
		}
	}
	noun := "item"
	if len(words) > 0 {
		noun = strings.TrimSuffix(words[len(words)-1], "s")
	}
	verb := map[string]string{
		http.MethodPost: "created", http.MethodPut: "updated", http.MethodPatch: "updated", http.MethodDelete: "deleted",
	}[method]
	// An action on an item ("/runs/{id}/cancel") is a verb already.
	if len(words) > 1 && strings.HasSuffix(pattern, "/"+words[len(words)-1]) && idParam != "" && method == http.MethodPost {
		return Route{Feature: feature, Action: strings.TrimSuffix(words[len(words)-2], "s") + "_" + words[len(words)-1],
			ResourceType: strings.TrimSuffix(words[len(words)-2], "s"), IDParam: idParam}
	}
	if verb == "" {
		verb = strings.ToLower(method)
	}
	return Route{Feature: feature, Action: noun + "_" + verb, ResourceType: noun, IDParam: idParam}
}

// draftKey holds the event a request is building, so its handler can name
// the item it acted on (Describe).
type draftKey struct{}

type draft struct {
	agent, resourceType, resourceID, name string
	taskID                                string
	quantity                              *float64
	unit                                  string
	meta                                  map[string]any
	skip                                  bool
}

// NoteResource lets a handler name what the current request acted on, for
// its usage event. Safe to call outside a tracked request (it does nothing).
func NoteResource(ctx context.Context, resourceType, resourceID, name string) {
	if d, ok := ctx.Value(draftKey{}).(*draft); ok {
		if resourceType != "" {
			d.resourceType = resourceType
		}
		if resourceID != "" {
			d.resourceID = resourceID
		}
		if name != "" {
			d.name = name
		}
	}
}

// DescribeTask links the current request's event to a board task.
func DescribeTask(ctx context.Context, taskID, title string) {
	if d, ok := ctx.Value(draftKey{}).(*draft); ok {
		d.taskID = taskID
		if title != "" && d.name == "" {
			d.name = title
		}
	}
}

// SkipRequest stops the current request being recorded: the handler
// recorded it itself.
func SkipRequest(ctx context.Context) {
	if d, ok := ctx.Value(draftKey{}).(*draft); ok {
		d.skip = true
	}
}

// HTTPMiddleware marks each authenticated request with its actor (so AI
// calls made while serving it are attributed) and records one usage event
// per meaningful request once it has been served. getUser/getOrg read the
// authenticated IDs; isAPIKey tells API-key calls apart.
func HTTPMiddleware(getUser, getOrg func(context.Context) string, isAPIKey func(context.Context) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			src := SourceWeb
			if isAPIKey != nil && isAPIKey(r.Context()) {
				src = SourceAPI
			}
			d := &draft{}
			ctx := WithActor(r.Context(), getOrg(r.Context()), getUser(r.Context()), src)
			ctx = context.WithValue(ctx, draftKey{}, d)
			// A mutating request's event ID is fixed before it is served, so
			// AI calls made while serving it (a chat reply) are linked to it.
			// A service that starts its own event (a launch) nests inside.
			var id uuid.UUID
			if mutating(r.Method) {
				id = uuid.New()
				ctx = WithEvent(ctx, id)
			}
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			start := time.Now()
			next.ServeHTTP(rec, r.WithContext(ctx))

			if d.skip || std.Load() == nil {
				return
			}
			rc := chi.RouteContext(r.Context())
			if rc == nil {
				return
			}
			rt, ok := Resolve(r.Method, rc.RoutePattern())
			if !ok {
				return
			}
			ev := Event{
				ID:           id,
				Feature:      rt.Feature,
				Action:       rt.Action,
				ResourceType: firstNonEmpty(d.resourceType, rt.ResourceType),
				ResourceID:   d.resourceID,
				ResourceName: d.name,
				AgentName:    d.agent,
				Quantity:     d.quantity,
				Unit:         d.unit,
				DurationMs:   Since(start),
				Metadata:     map[string]any{"method": r.Method, "route": rc.RoutePattern(), "http_status": rec.status},
			}
			if ev.ResourceID == "" && rt.IDParam != "" {
				ev.ResourceID = rc.URLParam(rt.IDParam)
			}
			if ev.ResourceType == "task" && d.taskID == "" {
				d.taskID = ev.ResourceID
			}
			ev.TaskID = ParseID(d.taskID)
			switch {
			case rec.status >= 500:
				ev.Status, ev.Error = StatusFailed, http.StatusText(rec.status)
			case rec.status >= 400:
				ev.Status, ev.Error = StatusFailed, http.StatusText(rec.status)
			default:
				ev.Status = StatusSuccess
			}
			// Detached: the request is finished, the event must still be kept.
			Track(context.WithoutCancel(ctx), ev)
		})
	}
}

// statusRecorder captures the response status. It forwards Flush so
// streamed replies (chat) keep streaming.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status, s.wroteHeader = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wroteHeader {
		s.wroteHeader = true
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack keeps WebSocket upgrades working behind the recorder.
func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("usage: response writer cannot hijack")
	}
	s.status, s.wroteHeader = http.StatusSwitchingProtocols, true
	return h.Hijack()
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
