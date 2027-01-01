package blog

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/audience"
	"github.com/jobshout/server/internal/model"
)

// Writer is the launch surface. BlogService satisfies it.
type Writer interface {
	Generate(ctx context.Context, orgID uuid.UUID, triggeredBy *uuid.UUID, source string, req model.GenerateBlogRequest) (*model.BlogRun, error)
}

// Module is the Article Writer specialist.
//
// All specialists are wired this way: own package, then one Register call.
func Module(w Writer) agentmodule.Module {
	m := agentmodule.Module{
		Steps:    CostSteps,
		Builtin:  model.BuiltinArticleWriter,
		Label:    "Article Writer",
		Icon:     "newspaper",
		TabSlug:  "articles",
		Hint:     "Give a topic and say who is reading. The writer picks its own title from sources.",
		Examples: []string{"Write an article on edge AI for developers"},
		ChatHint: "To write an article, call agent_execute on the Article Writer (or article_generate). Do not invent a topic. Ask who it is for — developers, a complete guide, a technote, or a business audience — rather than assuming developers.",
		Schema:   schema(),
		Seed:     Seed,
		Launch:   launch(w),
		AbsorbPrompt: func(prompt string, vals map[string]string) {
			if vals["topic"] == "" {
				vals["topic"] = prompt
			}
		},
	}
	// Stop from the Tasks page, when the service behind w can cancel.
	if c, ok := w.(interface {
		Cancel(ctx context.Context, orgID, id uuid.UUID) (*model.BlogRun, error)
	}); ok {
		m.Cancel = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := c.Cancel(ctx, orgID, runID)
			return err
		}
	}
	m.Status = RunStatus(w)
	WirePause(&m, w)
	return m
}

func schema() agentschema.Schema {
	return agentschema.Schema{
		Builtin:        model.BuiltinArticleWriter,
		SpecialistTool: "article_generate",
		Hint:           "Give a topic and say who is reading. The writer picks its own title from sources.",
		Fields: []agentschema.Field{
			{Key: "topic", Label: "Topic", Type: "text", Required: true, MinLength: 3, Placeholder: "e.g. Edge AI inference in 2026", Question: "What should I write about?"},
			{
				Key: "audience", Label: "Written for", Type: "select",
				Question: "Who is reading this — developers, or a business audience?",
				Default:  audience.DefaultKey,
				Help:     "Changes how it is researched, planned, written and reviewed, not just the wording.",
				Options:  audienceOptions(),
			},
			{Key: "industry", Label: "Industry (optional)", Type: "text", Placeholder: "e.g. NHS trusts, 3PL logistics, commercial property", Help: "Frames the examples and consequences for one sector."},
			{Key: "context", Label: "Context (optional)", Type: "textarea", Placeholder: "Angle, points to cover or avoid"},
			{Key: "blocks", Label: "Interactive blocks (optional)", Type: "textarea", Placeholder: "Poll: would you buy abroad?\nCallback form with name, email and phone", Help: "One per line. Each one asked for is built, or the run says why not."},
			{Key: "form_uuid", Label: "Existing form (optional)", Type: "text", Placeholder: "form UUID", Help: "One of the website's own forms to put in the article as it is."},
			{
				// FormDefault, not Default: launches apply Default server-side,
				// and chat or API launches that name no website must keep
				// filing where they did.
				Key: "destination", Label: "Namespace", Type: "website", FormDefault: "jobshout",
				Placeholder: "e.g. jobshout",
				Question:    "Which OpsAPI namespace should the article be published to?",
				Help:        "The OpsAPI namespace the article is filed in. A connected namespace reuses its saved key; a new one asks for its key once. Blank uses the writer's own website, else this ring's CMS.",
			},
			{Key: "model", Label: "Model override (optional)", Type: "text", Placeholder: "agent default"},
			{
				// Off by default: a launch files nothing until someone presses
				// Publish. On, the finished articles are filed where Publish
				// would file them, as drafts, like a scheduled run's.
				Key: "auto_publish", Label: "File the drafts on the website when finished", Type: "checkbox", Default: "false",
				Help: "Files the finished articles as drafts where Publish would, without a click. Nothing goes live: a person still publishes each draft.",
			},
		},
		TitleRules: []agentschema.TitleRule{
			{Prefix: "Write: ", FromKey: "topic", Fallback: "article"},
		},
		DescRules: []agentschema.DescRule{
			{Key: "topic", Prefix: "Topic: "},
			{Key: "audience", Prefix: "For: "},
			{Key: "industry", Prefix: "Industry: "},
			{Key: "context"},
		},
	}
}

// audienceOptions is the audience registry as schema picker entries.
//
// The mapping lives here rather than in the audience package because that
// package deliberately imports nothing from the server — it is consumed by
// model, research and blog, and a dependency on model would be a cycle.
//
// Adding a reader is adding a row to audience.profiles: the form, the chat
// interview and the schedule picker all read this.
func audienceOptions() []model.ClarifyOption {
	opts := audience.Options()
	out := make([]model.ClarifyOption, 0, len(opts))
	for _, o := range opts {
		out = append(out, model.ClarifyOption{Label: o.Label, Value: o.Value})
	}
	return out
}

// Seed is the built-in Article Writer.
func Seed(orgID uuid.UUID) *model.Agent {
	desc := "Writes SEO-optimised articles in markdown for whichever audience a run names — developer deep dives, complete guides, developer technotes, or plain-English business briefings — converts them to HTML, and files them for review as CMS drafts and in the JobShout.com Insights review queue."
	prompt := "You are a content writer. Every run tells you who is reading — a developer audience, an engineer who wants the task solved, or a business manager who does not write code — and that decides how you research, structure and write the piece, not just its wording. You produce high-quality, SEO-optimised articles in pure markdown: a single H1 title, H2/H3 structure, and code only where the reader is someone who would run it. You write from verified sources and never invent a citation."
	return &model.Agent{
		ID:           uuid.New(),
		OrgID:        orgID,
		Name:         "Article Writer",
		Role:         "Content Writer",
		Description:  &desc,
		SystemPrompt: &prompt,
		Status:       "active",
		EngineType:   model.EngineGoNative,
		EngineConfig: map[string]any{},
		Metadata:     map[string]any{model.MetadataKeyBuiltin: model.BuiltinArticleWriter},
	}
}

func launch(w Writer) agentmodule.LaunchFunc {
	return func(ctx context.Context, in agentmodule.LaunchInput) (*agentmodule.LaunchOutput, error) {
		if w == nil {
			return nil, fmt.Errorf("article writer is not configured")
		}
		autoPublish, err := launchFlag(in.Values["auto_publish"])
		if err != nil {
			return nil, fmt.Errorf("auto_publish: %w", err)
		}
		uid := in.UserID
		tid := in.Task.ID
		// The launched agent writes the run: the Article Writer or a clone of
		// it, each with its own settings.
		var agentID *uuid.UUID
		if in.Agent != nil {
			id := in.Agent.ID
			agentID = &id
		}
		run, err := w.Generate(ctx, in.OrgID, &uid, in.Source, model.GenerateBlogRequest{
			AgentID: agentID,
			Briefs: []model.BlogBrief{{
				Topic:    strings.TrimSpace(in.Values["topic"]),
				Context:  strings.TrimSpace(in.Values["context"]),
				Blocks:   launchLines(in.Values["blocks"]),
				FormUUID: strings.TrimSpace(in.Values["form_uuid"]),
			}},
			Audience: strings.TrimSpace(in.Values["audience"]),
			Industry: strings.TrimSpace(in.Values["industry"]),
			Model:    strings.TrimSpace(in.Values["model"]),
			// A name only; the key stays sealed on the integration.
			Destination: strings.TrimSpace(in.Values["destination"]),
			TaskID:      &tid,
			AutoPublish: autoPublish,
		})
		if err != nil {
			return nil, err
		}
		id := run.ID
		link := "Article run started. Open /articles/" + id.String() + " when it finishes."
		if in.Task != nil && in.Task.Description != nil {
			prior := strings.TrimSpace(*in.Task.Description)
			if prior != "" {
				link = prior + "\n\n" + link
			}
		}
		return &agentmodule.LaunchOutput{
			RunID:       &id,
			Description: link,
			Message:     "Article run started",
			ExtraMeta:   map[string]any{model.TaskMetaRunID: id.String()},
		}, nil
	}
}

// launchFlag reads a checkbox launch value. Blank is off, so launches that
// never heard of the field keep their behaviour; anything unreadable is refused
// rather than guessed, because "on" files drafts on a website.
func launchFlag(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "false", "0", "no", "off":
		return false, nil
	case "true", "1", "yes", "on":
		return true, nil
	}
	return false, fmt.Errorf("want true or false, got %q", v)
}

// launchLines reads a one-per-line launch value, dropping blank lines.
func launchLines(v string) []string {
	var out []string
	for _, line := range strings.Split(v, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
