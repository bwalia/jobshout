"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import axios from "axios";
import { getBlogDestinations, getWebsiteForms } from "@/lib/api/blog";
import { useBlogConfig, useLaunchWriter } from "@/lib/hooks/useBlog";
import { useAgent, useAgents } from "@/lib/hooks/useAgents";
import { useLaunchProject } from "@/lib/hooks/useLaunchProject";
import { useAgentSchemas } from "@/lib/hooks/useAgentSchemas";
import { fieldDefault, fieldOptions } from "@/lib/agents/input-schemas";
import { WRITER_SETTING_KEYS, type BlogBrief } from "@/lib/types/blog";
import { AddWebsiteForm } from "@/components/blog/AddWebsiteForm";

/**
 * The Article Writer's builtin marker. Its audience choices come from
 * GET /agent-schemas rather than a list kept here — one schema, in Go, which
 * the web reads. See .claude/rules/agent-modules.md.
 */
const ARTICLE_WRITER = "article_writer";

/** The website picker's "add one" entry; never a real integration name. */
const ADD_WEBSITE = "\u0000add";

/** Matches blog.HardMaxArticles on the server, which truncates beyond this. */
const HARD_MAX_ARTICLES = 10;

/** Matches model.MaxArticleBlocks on the server. */
const MAX_BLOCKS = 10;

/** Quick picks for the blocks box: each adds a request line to finish. */
const BLOCK_CHIPS = [
  "Calculator",
  "Lead form",
  "Poll",
  "Quiz",
  "Survey",
  "Chart",
  "Download",
  "Newsletter",
  "Booking",
];

/** A brief plus the local id React needs to keep inputs stable across edits. */
interface BriefRow extends BlogBrief {
  id: number;
  /** The blocks box as typed: one request per line. */
  blocksText: string;
}

let nextRowID = 0;
function newRow(): BriefRow {
  return { id: nextRowID++, topic: "", context: "", blocksText: "", form_uuid: "" };
}

/** Why the website's forms could not be read, in the server's words, never a status code. */
function formsError(err: unknown): string {
  const data: unknown = axios.isAxiosError(err) ? err.response?.data : undefined;
  const said = data && typeof data === "object" && "error" in data ? data.error : undefined;
  return typeof said === "string" && said ? said : "Could not read the website's forms. Try again in a minute.";
}

/** The block requests in a blocks box: one per line (or separated by ";"). */
function blockLines(text: string): string[] {
  return text
    .split(/[\n;]/)
    .map((l) => l.trim())
    .filter(Boolean);
}

/**
 * Briefs the Article Writer. One box per article: a topic to research and
 * optional guidance shaping how it gets written.
 *
 * This replaced a single textarea split on newlines. That form could only
 * express a list of subjects — there was nowhere to say who the piece is for or
 * what to avoid, and a topic containing a line break silently became two
 * articles.
 */
export function GenerateArticleDialog({
  open,
  onClose,
  agentId,
}: {
  open: boolean;
  onClose: () => void;
  /** The writer agent to run as — the original or a clone. */
  agentId?: string;
}) {
  const router = useRouter();
  const generate = useLaunchWriter();
  const { projects, projectId, setProjectId } = useLaunchProject();
  // Outputs names no writer: run as the Article Writer itself, not a clone.
  const { data: agentList } = useAgents({ per_page: 100 });
  const writers = (agentList?.data ?? []).filter(
    (a) => a.metadata?.builtin === ARTICLE_WRITER
  );
  const writerId =
    agentId ??
    (writers.find((a) => a.name === "Article Writer") ?? writers[0])?.id;
  const [rows, setRows] = useState<BriefRow[]>([newRow()]);
  const [model, setModel] = useState("");
  // The reader and sector apply to the whole run: one dialog writes one kind
  // of piece, and a per-row picker would be a choice nobody wants to make five
  // times. A brief can still override it over the API.
  const [runAudience, setRunAudience] = useState("");
  const [industry, setIndustry] = useState("");
  // The OpsAPI website (integration name) to file in; "" is the writer's own
  // website, else this ring's CMS.
  const [destination, setDestination] = useState("");
  const [addingSite, setAddingSite] = useState(false);

  const { data: config } = useBlogConfig();
  const { data: agent } = useAgent(agentId ?? "");
  const { data: destinations } = useQuery({
    queryKey: ["blog-destinations"],
    queryFn: getBlogDestinations,
    enabled: open,
  });
  const sites = destinations ?? [];
  const agentSite =
    typeof agent?.engine_config?.[WRITER_SETTING_KEYS.destination] === "string"
      ? (agent.engine_config[WRITER_SETTING_KEYS.destination] as string)
      : "";
  // The forms of the website the run files to, for "Use an existing form".
  const formsSite = destination || agentSite;
  const websiteForms = useQuery({
    queryKey: ["website-forms", formsSite],
    queryFn: () => getWebsiteForms(formsSite),
    enabled: open && !addingSite,
    retry: false,
  });
  const tooManyBlocks = rows.some((r) => blockLines(r.blocksText).length > MAX_BLOCKS);
  const defaultLabel = agentSite
    ? `Writer's website (${agentSite})`
    : config?.cms_namespace
      ? `Default (${config.cms_namespace})`
      : "Default (no CMS set up on this ring)";

  const { data: agentCatalog } = useAgentSchemas();
  const catalog = agentCatalog ?? [];
  const audiences = fieldOptions(catalog, ARTICLE_WRITER, "audience");
  const defaultAudience = fieldDefault(catalog, ARTICLE_WRITER, "audience");

  const filled = rows.filter((r) => r.topic.trim() !== "");
  const atCap = rows.length >= HARD_MAX_ARTICLES;
  const canSubmit =
    filled.length > 0 &&
    !generate.isPending &&
    !addingSite &&
    !tooManyBlocks &&
    Boolean(projectId) &&
    Boolean(writerId);

  if (!open) return null;

  function updateRow(id: number, patch: Partial<BriefRow>) {
    setRows((prev) =>
      prev.map((r) => (r.id === id ? { ...r, ...patch } : r))
    );
  }

  // A chip adds a request line to finish ("Poll: "). A download is the
  // website's own form, so its chip points at the form picker instead.
  function addBlock(row: BriefRow, chip: string) {
    if (chip === "Download") {
      document.getElementById(`form-${row.id}`)?.focus();
      return;
    }
    const text = row.blocksText.trimEnd();
    updateRow(row.id, { blocksText: `${text ? `${text}\n` : ""}${chip}: ` });
    document.getElementById(`blocks-${row.id}`)?.focus();
  }

  function addRow() {
    setRows((prev) => [...prev, newRow()]);
  }

  function removeRow(id: number) {
    // Never drop to zero rows — an empty dialog gives the user nothing to type
    // into and no obvious way back.
    setRows((prev) => (prev.length === 1 ? prev : prev.filter((r) => r.id !== id)));
  }

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!canSubmit) return;

    if (!writerId || !projectId) return;

    // One board task per article, each its own run: the same launch as New
    // task, Run task and chat, so every article shows on Tasks.
    const launches = filled.map((r) => {
      const values: Record<string, string> = { topic: r.topic.trim() };
      const set = (k: string, v: string | undefined) => {
        if (v && v.trim()) values[k] = v.trim();
      };
      set("context", r.context);
      set("blocks", blockLines(r.blocksText).join("\n"));
      set("form_uuid", r.form_uuid);
      set("audience", runAudience);
      set("industry", industry);
      set("model", model);
      set("destination", destination);
      return { agentId: writerId, projectId, values };
    });

    generate.mutate(launches, {
      onSuccess: (results) => {
        setRows([newRow()]);
        setModel("");
        setRunAudience("");
        setIndustry("");
        setDestination("");
        setAddingSite(false);
        onClose();
        // One article: watch it work. Several: Outputs lists them all.
        const runId = results.length === 1 ? results[0].run_id : null;
        if (runId) router.push(`/articles/${runId}`);
      },
    });
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm">
      <form
        onSubmit={handleSubmit}
        className="flex max-h-[90vh] w-full max-w-2xl flex-col rounded-lg border border-border bg-card shadow-xl"
      >
        <div className="border-b border-border p-6 pb-4">
          <h2 className="text-lg font-semibold text-foreground">
            Write articles
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            Give each article a topic to research. The writer finds current
            sources, chooses its own title from what it learns, and cites what it
            used. Nothing reaches the CMS until you say so.
          </p>
        </div>

        <div className="flex-1 space-y-4 overflow-y-auto p-6">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="sm:col-span-2">
              <label htmlFor="launch-project" className="text-xs text-muted-foreground">
                Project
              </label>
              {projects.length === 0 ? (
                <p className="mt-1 text-sm text-muted-foreground">
                  Create a project first: each article is a task filed under one.
                </p>
              ) : (
                <select
                  id="launch-project"
                  value={projectId}
                  onChange={(e) => setProjectId(e.target.value)}
                  className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground"
                >
                  {projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              )}
              <p className="mt-1 text-2xs text-muted-foreground">
                Each article becomes a task here, so it shows on Tasks too.
              </p>
            </div>
            <div>
              <label htmlFor="audience" className="text-xs text-muted-foreground">
                Written for
              </label>
              <select
                id="audience"
                value={runAudience || defaultAudience}
                onChange={(e) =>
                  setRunAudience(
                    e.target.value === defaultAudience ? "" : e.target.value
                  )
                }
                disabled={audiences.length === 0}
                className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground disabled:opacity-60"
              >
                {audiences.length === 0 ? (
                  <option value="">Loading audiences…</option>
                ) : (
                  audiences.map((a) => (
                    <option key={a.value} value={a.value}>
                      {a.label}
                    </option>
                  ))
                )}
              </select>
            </div>
            <div>
              <label htmlFor="industry" className="text-xs text-muted-foreground">
                Industry{" "}
                <span className="text-muted-foreground">(optional)</span>
              </label>
              <input
                id="industry"
                value={industry}
                onChange={(e) => setIndustry(e.target.value)}
                placeholder="NHS trusts, 3PL logistics"
                className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground"
              />
            </div>
            <div className="sm:col-span-2">
              <label htmlFor="destination" className="text-xs text-muted-foreground">
                Website
              </label>
              <select
                id="destination"
                value={addingSite ? ADD_WEBSITE : destination}
                onChange={(e) => {
                  if (e.target.value === ADD_WEBSITE) {
                    setAddingSite(true);
                    return;
                  }
                  setAddingSite(false);
                  setDestination(e.target.value);
                }}
                className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground"
              >
                <option value="">{defaultLabel}</option>
                {sites.map((d) => (
                  <option key={d.name} value={d.name} disabled={!d.ready}>
                    {d.name} — {d.namespace || "no namespace"}
                    {d.ready ? "" : " (needs its key or namespace)"}
                  </option>
                ))}
                <option value={ADD_WEBSITE}>+ Add a website…</option>
              </select>
              {sites.length === 0 && !addingSite && (
                <p className="mt-1 text-2xs text-muted-foreground">
                  Publishing to another OpsAPI namespace, such as jobshout? Add
                  it once and every later article can pick it.
                </p>
              )}
            </div>
            {addingSite && (
              <div className="sm:col-span-2">
                <AddWebsiteForm
                  takenNames={sites.map((d) => d.name.toLowerCase())}
                  onSaved={(name) => {
                    setDestination(name);
                    setAddingSite(false);
                  }}
                  onCancel={() => setAddingSite(false)}
                />
              </div>
            )}
            <p className="text-2xs text-muted-foreground sm:col-span-2">
              This applies to every article below. It changes how each one is
              researched, structured, written and reviewed — a business briefing
              is not a developer article with simpler words.
            </p>
          </div>

          {rows.map((row, i) => (
            <div
              key={row.id}
              className="rounded-md border border-border bg-background/40 p-4"
            >
              <div className="flex items-center justify-between">
                <span className="text-2xs font-medium uppercase tracking-wide text-muted-foreground">
                  Article {i + 1}
                </span>
                {rows.length > 1 && (
                  <button
                    type="button"
                    onClick={() => removeRow(row.id)}
                    className="text-2xs text-muted-foreground transition-colors hover:text-destructive"
                    aria-label={`Remove article ${i + 1}`}
                  >
                    Remove
                  </button>
                )}
              </div>

              <label
                htmlFor={`topic-${row.id}`}
                className="mt-3 block text-xs text-muted-foreground"
              >
                Topic
              </label>
              <input
                id={`topic-${row.id}`}
                autoFocus={i === 0}
                value={row.topic}
                onChange={(e) => updateRow(row.id, { topic: e.target.value })}
                placeholder="Kubernetes Gateway API replacing Ingress"
                className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground"
              />

              <label
                htmlFor={`context-${row.id}`}
                className="mt-3 block text-xs text-muted-foreground"
              >
                Context{" "}
                <span className="text-muted-foreground">(optional)</span>
              </label>
              <textarea
                id={`context-${row.id}`}
                rows={2}
                value={row.context ?? ""}
                onChange={(e) => updateRow(row.id, { context: e.target.value })}
                placeholder="Angle, points to cover, things to avoid, links to read (e.g. https://www.gov.uk/…)"
                className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground"
              />

              <label
                htmlFor={`blocks-${row.id}`}
                className="mt-3 block text-xs text-muted-foreground"
              >
                Interactive blocks{" "}
                <span className="text-muted-foreground">(optional)</span>
              </label>
              <div className="mt-1 flex flex-wrap gap-1.5">
                {BLOCK_CHIPS.map((chip) => (
                  <button
                    key={chip}
                    type="button"
                    onClick={() => addBlock(row, chip)}
                    className="rounded-full border border-border px-2.5 py-0.5 text-2xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                  >
                    + {chip}
                  </button>
                ))}
              </div>
              <textarea
                id={`blocks-${row.id}`}
                rows={2}
                value={row.blocksText}
                onChange={(e) => updateRow(row.id, { blocksText: e.target.value })}
                placeholder={"Poll: would you buy abroad?\nCallback form with name, email and phone"}
                className="mt-1.5 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground"
              />
              <p
                className={
                  blockLines(row.blocksText).length > MAX_BLOCKS
                    ? "mt-1 text-2xs text-destructive"
                    : "mt-1 text-2xs text-muted-foreground"
                }
              >
                {blockLines(row.blocksText).length > MAX_BLOCKS
                  ? `An article holds at most ${MAX_BLOCKS} blocks. Remove ${blockLines(row.blocksText).length - MAX_BLOCKS}.`
                  : "One per line. Each one asked for is built, or the run says why not."}
              </p>

              <label
                htmlFor={`form-${row.id}`}
                className="mt-3 block text-xs text-muted-foreground"
              >
                Use an existing form{" "}
                <span className="text-muted-foreground">(optional)</span>
              </label>
              <select
                id={`form-${row.id}`}
                value={row.form_uuid ?? ""}
                onChange={(e) => updateRow(row.id, { form_uuid: e.target.value })}
                disabled={!websiteForms.data}
                className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground disabled:opacity-60"
              >
                <option value="">
                  {websiteForms.isLoading
                    ? "Loading the website's forms…"
                    : websiteForms.data?.length === 0
                      ? "This website has no published forms yet"
                      : "None"}
                </option>
                {websiteForms.data?.map((f) => (
                  <option key={f.uuid} value={f.uuid}>
                    {f.title}
                    {f.template ? " (template: the article gets a copy)" : ""}
                  </option>
                ))}
              </select>
              <p className="mt-1 text-2xs text-muted-foreground">
                {websiteForms.isError
                  ? formsError(websiteForms.error)
                  : "A form made in the website's form builder, such as a download, goes in as it is."}
              </p>
            </div>
          ))}

          <button
            type="button"
            onClick={addRow}
            disabled={atCap}
            className="w-full rounded-md border border-dashed border-border py-2 text-sm text-muted-foreground transition-colors hover:bg-accent disabled:cursor-not-allowed disabled:opacity-50"
          >
            + Add another article
          </button>

          <div>
            <label htmlFor="model" className="text-xs text-muted-foreground">
              Model <span className="text-muted-foreground">(optional)</span>
            </label>
            <input
              id="model"
              value={model}
              onChange={(e) => setModel(e.target.value)}
              placeholder="Leave blank to use the configured default"
              className="mt-1 w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground"
            />
          </div>
        </div>

        <div className="flex items-center justify-between gap-2 border-t border-border p-6 pt-4">
          <p className="text-2xs text-muted-foreground">
            {filled.length} article{filled.length === 1 ? "" : "s"}
            {atCap && (
              <span>
                {" "}
                — maximum is {HARD_MAX_ARTICLES}
              </span>
            )}
            {agentList && !writerId && (
              <span className="text-destructive">
                {" "}
                — no Article Writer agent in this organisation
              </span>
            )}
          </p>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="rounded-md border border-border px-4 py-2 text-sm text-muted-foreground transition-colors hover:bg-accent"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={!canSubmit}
              className="rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90 disabled:opacity-50"
            >
              {generate.isPending ? "Starting..." : "Write"}
            </button>
          </div>
        </div>
      </form>
    </div>
  );
}
