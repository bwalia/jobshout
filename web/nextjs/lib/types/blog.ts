/**
 * Article generator types — mirrors `model.BlogRun` and friends on the server.
 * Field names are the wire format (snake_case); Go pointers become `T | null`.
 */

export type BlogRunStatus =
  | "pending"
  | "running"
  /** Pause asked: the article in progress finishes, then the run pauses. */
  | "pausing"
  /** Paused between articles; resume it from Tasks. */
  | "paused"
  | "completed"
  | "failed"
  | "cancelled";

/** "Trying again at 14:20", or null when no automatic publish is due. */
export function nextPublishLabel(run: BlogRun): string | null {
  if (run.published_at || !run.next_publish_at) return null;
  const at = new Date(run.next_publish_at);
  if (at.getTime() <= Date.now()) return "Trying again shortly.";
  return `Trying again at ${at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}.`;
}

/** Still writing: pending, running, or finishing an article before it pauses. */
export function isBlogRunWriting(status: BlogRunStatus | undefined): boolean {
  return status === "pending" || status === "running" || status === "pausing";
}

/** Step keys, in the order the pipeline moves through them. */
export type BlogStepKey =
  | "queued"
  | "discovering"
  | "researching"
  | "outlining"
  | "generating"
  | "reviewing"
  | "revising"
  | "expanding"
  | "illustrating"
  | "converting"
  | "generated"
  | "publishing"
  | "published";

/**
 * `skipped` marks a step that was never needed — a draft the reviewer had no
 * complaints about is never revised. It is distinct from `pending` so a
 * finished run does not look like it stalled.
 */
export type StepStatus =
  | "pending"
  | "running"
  | "done"
  | "failed"
  | "skipped";

/** One entry in a run's progress trace. */
export interface BlogStep {
  key: BlogStepKey;
  label: string;
  /**
   * Which agent performs this step. A run is a collaboration — the Research
   * Agent gathers sources, the Article Writer turns them into a piece — and
   * naming that makes the handover visible. Absent on runs written before the
   * field existed.
   */
  agent?: string;
  status: StepStatus;
  started_at?: string;
  completed_at?: string;
  error?: string;
}

/** One source an article cites. Every reference was retrieved and verified. */
export interface BlogReference {
  url: string;
  title: string;
  site?: string;
  published_at?: string;
}

/** Per-article summary carried on the run. The body is fetched separately. */
export interface BlogRunArticle {
  id: string;
  /** What the agent was asked to write about. */
  topic: string;
  /** What the agent decided to call it, after researching the topic. */
  title: string;
  slug: string;
  path: string;
  word_count: number;
  /** How well-sourced the article is, without loading its references. */
  reference_count: number;
  /** The opening lines, filled in when runs are listed. */
  excerpt?: string;
  /** The cover image, when the run drew one. */
  cover_image_url?: string;
}

/**
 * A generated article: the markdown, the HTML it converts to, and where it
 * ended up in the CMS once published.
 */
export interface BlogArticle {
  id: string;
  run_id: string;
  org_id: string;
  topic: string;
  title: string;
  slug: string;
  path: string;
  /** The verified sources this article cites, in citation order. */
  references: BlogReference[];
  markdown: string;
  /** The body as sent to the CMS. */
  html: string;
  /** The CMS draft this article was posted as; null until published. */
  post_uuid: string | null;
  post_status: string | null;
  posted_at: string | null;
  /** The JobShout.com Insights item this article was filed as; null until sent. */
  insights_item_id: string | null;
  insights_slug: string | null;
  insights_status: string | null;
  insights_posted_at: string | null;
  word_count: number;
  created_at: string;
  /** Where the generated cover image lives; absent when the run drew none. */
  cover_image_url?: string;
  /** What the cover was asked for, so a reader can see why it looks as it does. */
  cover_image_prompt?: string;
  /** The settings behind the cover. The seed is what makes it reproducible. */
  cover_image_meta?: {
    provider?: string;
    model?: string;
    seed?: number;
    width?: number;
    height?: number;
    /** Alt text for the cover: from the vision model, else the title. */
    alt?: string;
  };
  /** What the last Redraw images did. Kept because the page stops waiting
   *  long before a redraw on the workstation ends. */
  image_redraw?: {
    at: string;
    notes: string[];
    figures_drawn: number;
    cover_redrawn: boolean;
  };
  /** The outcome of the last "Resend to OpsAPI". */
  last_resend?: BlogArticleResend;
  /** The article's interactive blocks, and the ones asked for that could not be built. */
  blocks?: BlogArticleBlock[];
  /** Figures in the article no source or checked block supports: check them before it goes live. */
  unchecked_figures?: string[];
}

/**
 * One interactive block in an article: a form on the website (a calculator,
 * lead form, poll …) that goes live with the post. A block the brief asked for
 * that could not be built is kept as not_built, with the reason.
 */
export interface BlogArticleBlock {
  key: string;
  kind: string;
  form_uuid?: string;
  public_id?: string;
  title: string;
  /** The website's embed code; its data-opsapi-form attribute is the form's public address. */
  embed_html?: string;
  /** built: a draft form made for the post; existing: one of the website's own forms. */
  status: "built" | "existing" | "not_built";
  reason?: string;
}

/** One of a website's own forms a brief can put in its article. */
export interface WebsiteForm {
  uuid: string;
  title: string;
  kind?: string;
  status: string;
  /** A starting point: the article gets a copy of it. */
  template: boolean;
}

/** One "Resend to OpsAPI": the stored article sent to its CMS again. */
export interface BlogArticleResend {
  at: string;
  /** updated = the existing post was rewritten in place; created = a new
   *  draft was filed (the article had none, or the CMS had deleted it). */
  result: "updated" | "created" | "failed";
  namespace?: string;
  post_uuid?: string;
  post_status?: string;
  error?: string;
}

export interface BlogRunOptions {
  /** The run finds its own topic instead of being given one. */
  trending?: boolean;
  trending_count?: number;
  focus?: string[];
  max_articles?: number;
  auto_publish?: boolean;
  /** The reader and sector the run was asked for; Retry replays these. */
  audience?: string;
  industry?: string;
  /** Which builtin agent the run belongs to; absent is the Article Writer. */
  writer?: string;
  /** The saved OpsAPI website the run files to, by name; absent is the ring's CMS. */
  destination?: string;
}

/**
 * A heading for a run. A trending run that failed while choosing its topic has
 * none, and "0 articles" read as a broken card rather than a run that never
 * got as far as picking a subject.
 */
export function blogRunTitle(run: BlogRun): string {
  if (run.topics.length === 1) return run.topics[0];
  const discovers =
    run.options?.trending || run.steps.some((s) => s.key === "discovering");
  if (run.topics.length === 0 && discovers) {
    const focus = run.options?.focus ?? [];
    return focus.length > 0
      ? `Trending in ${focus.join(", ")} — no topic chosen yet`
      : "Trending topic — not chosen yet";
  }
  return `${run.topics.length} articles`;
}

export interface BlogRun {
  id: string;
  org_id: string;
  agent_id: string | null;
  triggered_by: string | null;
  source: "api" | "schedule";
  status: BlogRunStatus;
  /** What the run was asked to write: a topic and its guidance, per article. */
  briefs: BlogBrief[];
  /** The same subjects without their context, kept for older runs. */
  topics: string[];
  model: string | null;
  /** How the run was asked to work; Retry replays these. */
  options?: BlogRunOptions;
  /** The CMS namespace the drafts were created in; null until published. */
  cms_namespace: string | null;
  articles: BlogRunArticle[];
  steps: BlogStep[];
  error_message: string | null;
  started_at: string | null;
  completed_at: string | null;
  published_at: string | null;
  /** When a failed automatic publish is tried again; absent when it won't be. */
  next_publish_at?: string | null;
  /** When the articles were filed in JobShout.com Insights; independent of the CMS. */
  insights_published_at: string | null;
  created_at: string;
}

/**
 * One article's instructions. The topic is a subject, not a title — the agent
 * researches it and chooses the title from what it finds.
 */
export interface BlogBrief {
  topic: string;
  /** Optional guidance: angle, points to hit, things to avoid. */
  context?: string;
  /**
   * Which reader this piece is written for — an `audience` key from the
   * Article Writer's schema. Omitted means the run's, and a run that names
   * none means the server default (a developer deep dive).
   *
   * The values are NOT enumerated here on purpose: they live in the Go
   * audience registry and reach the UI through GET /agent-schemas, so adding a
   * reader does not mean editing TypeScript.
   */
  audience?: string;
  /** Free-text sector framing, e.g. "NHS trusts". Omitted means none. */
  industry?: string;
  /** Interactive blocks to build, one request each ("Poll: would you buy abroad?"). Each is built, or the run says why not. */
  blocks?: string[];
  /** One of the website's own forms to put in the article (a template is copied first). */
  form_uuid?: string;
}

export interface GenerateBlogRequest {
  briefs: BlogBrief[];
  model?: string;
  max_articles?: number;
  /** The run's default reader and sector; every brief inherits them. */
  audience?: string;
  industry?: string;
  /** Which builtin agent the run belongs to; omitted is the Article Writer. */
  writer?: string;
  /** The writer agent (the original or a clone) that writes and owns the run. */
  agent_id?: string;
  /** Discover a trending topic instead of taking one from `briefs`. */
  trending?: boolean;
  trending_count?: number;
  /** Files the finished articles in the CMS without waiting for a click. */
  auto_publish?: boolean;
  /**
   * A saved OpsAPI website (integration name) to file in, overriding the
   * writer's own. Omitted uses the writer's website, else the ring's CMS.
   */
  destination?: string;
}

/**
 * What the UI needs to decide which actions to offer. `can_publish` is false
 * when the server has no CMS connection configured, in which case articles can
 * still be generated and read — they just cannot be filed as drafts.
 */
export interface BlogConfig {
  can_publish: boolean;
  /** The ring's own CMS namespace, where a run with no website files; "" if none. */
  cms_namespace?: string;
  /** This ring's OpsAPI URL, the default for a new website; "" if none. */
  opsapi_base_url?: string;
  /** Whether a website's key is stored encrypted here; false = saving one is refused. */
  keys_sealed?: boolean;
  /** Whether JobShout.com Insights is reachable, for "Send to Insights". */
  can_publish_insights: boolean;
  /** Whether the Content Writer's "Publish live" works end to end. */
  can_publish_live?: boolean;
  /** This ring's public jobshout.com site, for links to published articles. */
  insights_site_url?: string;
  /**
   * The provider the writing pipeline is bound to at startup. The model picker
   * filters on it: the pipeline sends a bare model name to this one provider,
   * so a model from any other provider could only fail once a run started.
   */
  provider: string;
  /** Which model each role uses when neither the agent nor the run names one. */
  effective_models: Partial<Record<ModelRole, string>>;
  /** Which model the benchmark favoured for each role, and why. */
  recommended_models: ModelRecommendation[];
}

/** The two kinds of call the writing pipeline makes. */
export type ModelRole = "prose" | "structured";

/**
 * A measured suggestion for one role.
 *
 * Advice, not a default — the picker labels the suggested model, it does not
 * select it. `model` may name something this deployment has never pulled, in
 * which case no badge is shown rather than a recommendation you cannot take.
 */
export interface ModelRecommendation {
  role: ModelRole;
  /** What the setting is called in the UI. */
  label: string;
  model: string;
  reason: string;
  /** The cost of taking the advice, where there is one. */
  caveat?: string;
  /** Which calls the setting governs. */
  covers: string;
  /** The LLM provider the recommended model belongs to ("ollama"). */
  provider?: string;
}

/** A website a writer agent can file to — an opsapi integration, never its key. */
export interface BlogDestination {
  name: string;
  base_url: string;
  namespace: string;
  /** False when the integration is missing its key, namespace or URL. */
  ready: boolean;
}

/**
 * Whether a namespace is already a saved website of the org, from
 * GET /blogs/destinations/check. It never carries the key: `ready` only says
 * whether the stored one is usable.
 */
export interface WebsiteCheck {
  namespace: string;
  base_url: string;
  exists: boolean;
  name?: string;
  integration_id?: string;
  ready: boolean;
  /** The ring's own CMS namespace: connected with the ring's key, not saved by the org. */
  ring?: boolean;
}

/**
 * A writer agent's settings, stored in its engine_config. They are how one
 * writer is set up for a website or project without code, and they travel with
 * the agent when it is exported from one ring and imported into another.
 */
export const WRITER_SETTING_KEYS = {
  style: "writer_style",
  audience: "writer_audience",
  industry: "writer_industry",
  focus: "writer_focus",
  destination: "writer_destination",
  rules: "writer_rules",
  author: "writer_author",
  categories: "writer_categories",
  tags: "writer_tags",
  cmsImages: "writer_cms_images",
  /** What this writer's covers are (COVER_STYLES); empty is the ring's style. */
  coverStyle: "writer_cover_style",
  /** Files posts as published instead of as drafts. */
  publishLive: "writer_publish_live",
  /** The first version of `blocks`: true was "a calculator when it helps". Still written for older servers. */
  interactive: "writer_interactive",
  /** When the writer adds blocks of its own: "off", "helpful" or "always". */
  blocks: "writer_blocks",
  /** The kinds of block it may add on its own; empty is every kind. */
  blockKinds: "writer_block_kinds",
  /** The contact details a lead or booking block asks for. */
  leadFields: "writer_lead_fields",
  consentText: "writer_consent_text",
  /** A block that collects contact details is only built when this is set. */
  privacyURL: "writer_privacy_url",
  retentionDays: "writer_retention_days",
  /** Added to every block and to the end of every post. */
  disclaimer: "writer_disclaimer",
  /** Pages research reads first for every article. */
  sources: "writer_sources",
} as const;
