package usage

import (
	"fmt"
	"strings"
)

// Features: the product areas events are grouped under. Labels are what the
// dashboard shows.
const (
	FeatureAgents      = "Agents"
	FeatureVideo       = "Video Producer"
	FeatureTasks       = "Tasks"
	FeatureChat        = "Chat"
	FeatureArticles    = "Article Writer"
	FeatureImages      = "Images"
	FeatureWorkflows   = "Workflows"
	FeatureSchedules   = "Schedules"
	FeatureResearch    = "Research"
	FeatureMail        = "Mail"
	FeatureMarketing   = "Marketing Email"
	FeatureSocial      = "Social Media"
	FeatureCareer      = "Career"
	FeatureSecurity    = "Security"
	FeatureCourses     = "Courses"
	FeatureProjects    = "Projects"
	FeatureIntegration = "Integrations"
	FeatureAccount     = "Account"
	FeatureBilling     = "Billing"
	FeatureSettings    = "Settings"
	FeatureFinance     = "Finance"
	FeatureOther       = "Other"
)

// phrases turns an action into "what happened", past tense: the form with
// the resource name (%s) and the form for when there is none.
var phrases = map[string][2]string{
	"login":             {"Signed in", "Signed in"},
	"login_failed":      {"Sign-in failed", "Sign-in failed"},
	"signup":            {"Created an account", "Created an account"},
	"logout":            {"Signed out", "Signed out"},
	"logout_all":        {"Signed out everywhere", "Signed out everywhere"},
	"agent_run":         {"Ran %s", "Ran an agent"},
	"agent_created":     {"Created agent %s", "Created an agent"},
	"agent_updated":     {"Updated agent %s", "Updated an agent"},
	"agent_deleted":     {"Deleted an agent", "Deleted an agent"},
	"agent_cloned":      {"Cloned agent %s", "Cloned an agent"},
	"agent_imported":    {"Imported an agent", "Imported an agent"},
	"agent_exported":    {"Exported agent %s", "Exported an agent"},
	"agent_executed":    {"Ran agent %s", "Ran an agent"},
	"task_created":      {"Created task %s", "Created a task"},
	"task_updated":      {"Updated task %s", "Updated a task"},
	"task_moved":        {"Moved task %s", "Moved a task"},
	"task_completed":    {"Completed task %s", "Completed a task"},
	"task_failed":       {"Task failed: %s", "A task failed"},
	"task_paused":       {"Paused task %s", "Paused a task"},
	"task_resumed":      {"Resumed task %s", "Resumed a task"},
	"task_stopped":      {"Stopped task %s", "Stopped a task"},
	"task_deleted":      {"Deleted task %s", "Deleted a task"},
	"task_run":          {"Ran task %s", "Ran a task"},
	"task_commented":    {"Commented on task %s", "Commented on a task"},
	"video_generated":   {"Generated a video: %s", "Generated a video"},
	"video_failed":      {"Video failed: %s", "A video failed"},
	"video_cancelled":   {"Cancelled video %s", "Cancelled a video"},
	"video_shared":      {"Shared a video: %s", "Shared a video"},
	"video_unshared":    {"Stopped sharing video %s", "Stopped sharing a video"},
	"video_downloaded":  {"Downloaded a video: %s", "Downloaded a video"},
	"chat_message":      {"Sent a chat message", "Sent a chat message"},
	"chat_started":      {"Started a chat", "Started a chat"},
	"chat_deleted":      {"Deleted a chat", "Deleted a chat"},
	"image_generated":   {"Generated an image: %s", "Generated an image"},
	"image_uploaded":    {"Uploaded an image", "Uploaded an image"},
	"article_generated": {"Started an article: %s", "Started an article"},
	"article_published": {"Published an article: %s", "Published an article"},
	"article_retried":   {"Retried an article: %s", "Retried an article"},
	"article_cancelled": {"Cancelled an article: %s", "Cancelled an article"},
	"article_deleted":   {"Deleted an article", "Deleted an article"},
	"cover_regenerated": {"Redrew a cover: %s", "Redrew an article cover"},
	"article_resent":    {"Re-sent an article: %s", "Re-sent an article"},
	"workflow_created":  {"Created workflow %s", "Created a workflow"},
	"workflow_run":      {"Ran workflow %s", "Ran a workflow"},
	"schedule_created":  {"Created schedule %s", "Created a schedule"},
	"schedule_run":      {"Ran schedule %s", "Ran a schedule"},
	"research_run":      {"Researched %s", "Ran research"},
	"email_sent":        {"Sent an email: %s", "Sent an email"},
	"email_drafted":     {"Drafted an email reply", "Drafted an email reply"},
	"inbox_synced":      {"Synced the inbox", "Synced the inbox"},
	"report_downloaded": {"Downloaded a report: %s", "Downloaded a report"},
	"file_uploaded":     {"Uploaded a file: %s", "Uploaded a file"},
	"api_key_created":   {"Created an API key", "Created an API key"},
	"api_key_revoked":   {"Revoked an API key", "Revoked an API key"},
	"checkout_started":  {"Opened checkout", "Opened checkout"},
	"billing_portal":    {"Opened billing", "Opened billing"},
	"post_published":    {"Published a post", "Published a post"},
	"pentest_started":   {"Started a security test: %s", "Started a security test"},
	"review_started":    {"Started a PR review: %s", "Started a PR review"},
	"course_started":    {"Started a course: %s", "Started a course"},
	"multi_agent_run":   {"Ran a multi-agent job", "Ran a multi-agent job"},
}

// Describe is the plain-English line for an event.
func Describe(action, name string) string {
	name = strings.TrimSpace(name)
	quoted := ""
	if name != "" {
		quoted = fmt.Sprintf("“%s”", name)
	}
	if p, ok := phrases[action]; ok {
		if quoted == "" || !strings.Contains(p[0], "%s") {
			return p[1]
		}
		return fmt.Sprintf(p[0], quoted)
	}
	s := Humanize(action)
	if quoted != "" {
		s += ": " + quoted
	}
	return s
}

// Humanize turns snake_case into a sentence: "task_paused" → "Task paused".
func Humanize(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Link is the in-app page for an event's resource ("" when none).
func Link(resourceType, resourceID string, taskID string) string {
	switch resourceType {
	case "task", "video", "task_run":
		if taskID != "" {
			return "/panel/tasks?task=" + taskID
		}
		if resourceType == "task" && resourceID != "" {
			return "/panel/tasks?task=" + resourceID
		}
	case "agent":
		if resourceID != "" {
			return "/panel/agents/" + resourceID
		}
	case "article":
		if resourceID != "" {
			return "/articles/" + resourceID
		}
	case "workflow":
		if resourceID != "" {
			return "/workflows/" + resourceID
		}
	case "project":
		if resourceID != "" {
			return "/projects/" + resourceID
		}
	case "image":
		return "/images"
	case "chat":
		return "/chat"
	case "schedule":
		return "/panel/scheduler"
	}
	if taskID != "" {
		return "/panel/tasks?task=" + taskID
	}
	return ""
}
