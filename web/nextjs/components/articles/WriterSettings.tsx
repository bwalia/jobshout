"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Loader2, Save, Settings2 } from "lucide-react";
import { toast } from "sonner";
import { cloneAgent } from "@/lib/api/agents";
import { getBlogDestinations } from "@/lib/api/blog";
import { useAgent, useUpdateAgent } from "@/lib/hooks/useAgents";
import { useAgentSchemas } from "@/lib/hooks/useAgentSchemas";
import { fieldOptions } from "@/lib/agents/input-schemas";
import { WRITER_SETTING_KEYS as K } from "@/lib/types/blog";
import { AddWebsiteForm } from "@/components/blog/AddWebsiteForm";

const ARTICLE_WRITER = "article_writer";

/** The website picker's "add one" entry; never a real integration name. */
const ADD_WEBSITE = "\u0000add";

const inputClass =
  "mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function focusText(v: unknown): string {
  if (Array.isArray(v)) return v.filter((x) => typeof x === "string").join(", ");
  return str(v);
}

function list(text: string, sep: string | RegExp = ","): string[] {
  return text
    .split(sep)
    .map((s) => s.trim())
    .filter(Boolean);
}

function strings(v: unknown): string[] {
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : list(str(v));
}

/** What a writer's covers are (writer_cover_style); empty follows the ring. */
const COVER_STYLES = [
  { value: "", label: "This server's style" },
  { value: "poster", label: "Illustrated posters" },
  { value: "card", label: "Headline card" },
  { value: "diagram", label: "Dark diagram" },
  { value: "picture", label: "Generated picture" },
];

/** When the writer adds blocks of its own (writer_blocks). */
const BLOCK_MODES = [
  { value: "off", label: "Off: only blocks a brief asks for" },
  { value: "helpful", label: "When they help the reader" },
  { value: "always", label: "At least one in every post" },
];

/** The kinds the writer may add on its own. A download is the website's own form, chosen per brief. */
const BLOCK_KINDS = [
  { value: "calculator", label: "Calculator" },
  { value: "lead", label: "Lead form" },
  { value: "poll", label: "Poll" },
  { value: "quiz", label: "Quiz" },
  { value: "survey", label: "Survey" },
  { value: "chart", label: "Chart" },
  { value: "newsletter", label: "Newsletter" },
  { value: "booking", label: "Booking" },
  { value: "recommendation", label: "Recommendation" },
];

const LEAD_FIELDS = [
  { value: "name", label: "Name" },
  { value: "email", label: "Email" },
  { value: "phone", label: "Phone" },
  { value: "address", label: "Address" },
  { value: "contact_time", label: "Best time to contact" },
];

function toggle(values: string[], value: string, on: boolean): string[] {
  return on ? [...values.filter((v) => v !== value), value] : values.filter((v) => v !== value);
}

/**
 * A writer agent's own settings: style, content rules, keywords, reader,
 * website, and how posts are filed there (byline, categories, tags, images).
 * This is how
 * the Article Writer is set up for a website or project without code — clone
 * it, then change the clone's settings here. Schedules and launches that name
 * their own keywords or reader still win over these defaults.
 */
export function WriterSettings({ agentId }: { agentId: string }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const { data: agent } = useAgent(agentId);
  const update = useUpdateAgent();
  const { data: catalog } = useAgentSchemas();
  const audiences = fieldOptions(catalog ?? [], ARTICLE_WRITER, "audience");
  const { data: destinations } = useQuery({
    queryKey: ["blog-destinations"],
    queryFn: getBlogDestinations,
  });

  const [open, setOpen] = useState(false);
  const [style, setStyle] = useState("");
  const [focus, setFocus] = useState("");
  const [industry, setIndustry] = useState("");
  const [reader, setReader] = useState("");
  const [destination, setDestination] = useState("");
  const [rules, setRules] = useState("");
  const [author, setAuthor] = useState("");
  const [categories, setCategories] = useState("");
  const [tags, setTags] = useState("");
  const [cmsImages, setCmsImages] = useState(false);
  const [coverStyle, setCoverStyle] = useState("");
  const [publishLive, setPublishLive] = useState(false);
  const [sources, setSources] = useState("");
  const [blockMode, setBlockMode] = useState("off");
  const [blockKinds, setBlockKinds] = useState<string[]>([]);
  const [leadFields, setLeadFields] = useState<string[]>([]);
  const [consentText, setConsentText] = useState("");
  const [privacyURL, setPrivacyURL] = useState("");
  const [retentionDays, setRetentionDays] = useState("");
  const [disclaimer, setDisclaimer] = useState("");
  const [addingSite, setAddingSite] = useState(false);
  const [cloneName, setCloneName] = useState("");
  const [cloning, setCloning] = useState(false);

  useEffect(() => {
    const cfg = agent?.engine_config ?? {};
    setStyle(str(cfg[K.style]));
    setFocus(focusText(cfg[K.focus]));
    setIndustry(str(cfg[K.industry]));
    setReader(str(cfg[K.audience]));
    setDestination(str(cfg[K.destination]));
    setRules(str(cfg[K.rules]));
    setAuthor(str(cfg[K.author]));
    setCategories(focusText(cfg[K.categories]));
    setTags(focusText(cfg[K.tags]));
    setCmsImages(cfg[K.cmsImages] === true || cfg[K.cmsImages] === "true");
    setCoverStyle(str(cfg[K.coverStyle]));
    setPublishLive(cfg[K.publishLive] === true || cfg[K.publishLive] === "true");
    setSources(strings(cfg[K.sources]).join("\n"));
    // A writer saved before writer_blocks has only "a calculator when it helps".
    const mode = str(cfg[K.blocks]);
    const interactive = cfg[K.interactive] === true || cfg[K.interactive] === "true";
    setBlockMode(BLOCK_MODES.some((m) => m.value === mode) ? mode : interactive ? "helpful" : "off");
    setBlockKinds(strings(cfg[K.blockKinds]));
    const fields = strings(cfg[K.leadFields]);
    setLeadFields(fields.length > 0 ? fields : ["name", "email"]);
    setConsentText(str(cfg[K.consentText]));
    setPrivacyURL(str(cfg[K.privacyURL]));
    const days = cfg[K.retentionDays];
    setRetentionDays(typeof days === "number" || typeof days === "string" ? String(days) : "");
    setDisclaimer(str(cfg[K.disclaimer]));
  }, [agent]);

  if (!agent) return null;

  // site overrides the picked website: a website just added is saved at once.
  function save(site = destination) {
    if (!agent) return;
    const keywords = list(focus);
    update.mutate({
      id: agent.id,
      payload: {
        engine_config: {
          ...agent.engine_config,
          [K.style]: style.trim(),
          [K.focus]: keywords,
          [K.industry]: industry.trim(),
          [K.audience]: reader,
          [K.destination]: site,
          [K.rules]: rules.trim(),
          [K.author]: author.trim(),
          [K.categories]: list(categories),
          [K.tags]: list(tags),
          [K.cmsImages]: cmsImages,
          [K.coverStyle]: coverStyle,
          [K.publishLive]: publishLive,
          [K.sources]: list(sources, /\n/),
          [K.blocks]: blockMode,
          [K.interactive]: blockMode !== "off",
          [K.blockKinds]: blockKinds,
          [K.leadFields]: leadFields,
          [K.consentText]: consentText.trim(),
          [K.privacyURL]: privacyURL.trim(),
          // OpsAPI keeps responses for 1 to 3650 days; blank is the server's two years.
          [K.retentionDays]: retentionDays ? Math.min(3650, Math.max(1, Math.round(Number(retentionDays)) || 730)) : "",
          [K.disclaimer]: disclaimer.trim(),
        },
      },
    });
  }

  async function clone() {
    if (!agent) return;
    const name = cloneName.trim();
    if (!name) return;
    setCloning(true);
    try {
      const copy = await cloneAgent(agent.id, name);
      await queryClient.invalidateQueries({ queryKey: ["agents"] });
      toast.success(`Cloned as "${copy.name}". Set its style, keywords and website.`);
      router.push(`/panel/agents/${copy.id}`);
    } catch (err) {
      toast.error(`Clone failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setCloning(false);
    }
  }

  const selected = destinations?.find((d) => d.name === destination);

  return (
    <div className="rounded-lg border border-border bg-card">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left"
        aria-expanded={open}
      >
        <span className="flex items-center gap-2 text-sm font-medium text-foreground">
          <Settings2 className="h-4 w-4 text-muted-foreground" />
          Writer settings
        </span>
        <span className="truncate text-xs text-muted-foreground">
          {destination ? `Files to ${destination}` : "Files to the default website"}
          {focus ? ` · ${focus}` : ""}
        </span>
      </button>

      {open && (
        <div className="space-y-4 border-t border-border p-4">
          <div>
            <label htmlFor="writer-style" className="text-xs text-muted-foreground">
              Writing style
            </label>
            <textarea
              id="writer-style"
              rows={4}
              value={style}
              onChange={(e) => setStyle(e.target.value)}
              placeholder="e.g. Business and technology mix: lead with the benefit, then practical tips and tricks a team can try this week. 700–1,000 words, plain English, end with a short 'Try this' list."
              className={inputClass}
            />
          </div>

          <div>
            <label htmlFor="writer-rules" className="text-xs text-muted-foreground">
              Content rules
            </label>
            <textarea
              id="writer-rules"
              rows={4}
              value={rules}
              onChange={(e) => setRules(e.target.value)}
              placeholder="e.g. Never give financial or investment advice. Never promise or imply a return. Any figure must be dated and sourced."
              className={inputClass}
            />
            <p className="mt-1 text-xs text-muted-foreground">
              Stricter than the style: the writer checks its draft against these and fixes every break. One
              rule per line.
            </p>
          </div>

          <div>
            <label htmlFor="writer-sources" className="text-xs text-muted-foreground">
              Always read these sources
            </label>
            <textarea
              id="writer-sources"
              rows={3}
              value={sources}
              onChange={(e) => setSources(e.target.value)}
              placeholder={"https://www.gov.uk/stamp-duty-land-tax\nhttps://www.bankofengland.co.uk/monetary-policy"}
              className={inputClass}
            />
            <p className="mt-1 text-xs text-muted-foreground">
              Pages the writer reads first for every article, before searching. One address per line.
            </p>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="writer-focus" className="text-xs text-muted-foreground">
                Keywords
              </label>
              <input
                id="writer-focus"
                value={focus}
                onChange={(e) => setFocus(e.target.value)}
                placeholder="Agentic AI, FinTech, DevOps, SRE"
                className={inputClass}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                Comma-separated. Used when a run picks its own trending topic.
              </p>
            </div>
            <div>
              <label htmlFor="writer-industry" className="text-xs text-muted-foreground">
                Industry
              </label>
              <input
                id="writer-industry"
                value={industry}
                onChange={(e) => setIndustry(e.target.value)}
                placeholder="Banking, HealthTech, Education"
                className={inputClass}
              />
            </div>
            <div>
              <label htmlFor="writer-reader" className="text-xs text-muted-foreground">
                Written for
              </label>
              <select
                id="writer-reader"
                value={reader}
                onChange={(e) => setReader(e.target.value)}
                className={inputClass}
              >
                <option value="">Default reader</option>
                {audiences.map((a) => (
                  <option key={a.value} value={a.value}>
                    {a.label}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="writer-destination" className="text-xs text-muted-foreground">
                Website
              </label>
              <select
                id="writer-destination"
                value={addingSite ? ADD_WEBSITE : destination}
                onChange={(e) => {
                  if (e.target.value === ADD_WEBSITE) {
                    setAddingSite(true);
                    return;
                  }
                  setAddingSite(false);
                  setDestination(e.target.value);
                }}
                className={inputClass}
              >
                <option value="">Default website (set on the server)</option>
                {destinations?.map((d) => (
                  <option key={d.name} value={d.name}>
                    {d.name}
                    {d.ready ? "" : " (not ready)"}
                  </option>
                ))}
                {destination && !selected && (
                  <option value={destination}>{destination} (missing here)</option>
                )}
                <option value={ADD_WEBSITE}>+ Add a website…</option>
              </select>
              <p className="mt-1 text-xs text-muted-foreground">
                {selected ? (
                  `${selected.base_url} · ${selected.namespace}`
                ) : (
                  <>
                    {destination
                      ? "No website of this name is set up in this organisation yet. "
                      : "Add an OpsAPI namespace and its key with + Add a website…. "}
                    <Link href="/settings#integrations" className="underline hover:text-foreground">
                      Manage integrations
                    </Link>
                  </>
                )}
              </p>
            </div>
          </div>

          <fieldset className="grid gap-4 border-t border-border pt-4 sm:grid-cols-2">
            <legend className="mb-2 text-xs font-medium text-foreground">How posts are filed on the website</legend>
            <div>
              <label htmlFor="writer-author" className="text-xs text-muted-foreground">
                Byline
              </label>
              <input
                id="writer-author"
                value={author}
                onChange={(e) => setAuthor(e.target.value)}
                placeholder="Default byline (set on the server)"
                className={inputClass}
              />
            </div>
            <div>
              <label htmlFor="writer-categories" className="text-xs text-muted-foreground">
                Categories
              </label>
              <input
                id="writer-categories"
                value={categories}
                onChange={(e) => setCategories(e.target.value)}
                placeholder="Market insights"
                className={inputClass}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                Comma-separated names or slugs that already exist on the website. The first is the main one.
              </p>
            </div>
            <div>
              <label htmlFor="writer-tags" className="text-xs text-muted-foreground">
                Tags
              </label>
              <input
                id="writer-tags"
                value={tags}
                onChange={(e) => setTags(e.target.value)}
                placeholder="Tags for who it was written for"
                className={inputClass}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                Comma-separated. Replaces the default tags; readers see these.
              </p>
            </div>
            <div>
              <label htmlFor="writer-cover-style" className="text-xs text-muted-foreground">
                Covers
              </label>
              <select
                id="writer-cover-style"
                value={coverStyle}
                onChange={(e) => setCoverStyle(e.target.value)}
                className={inputClass}
              >
                {COVER_STYLES.map((s) => (
                  <option key={s.value} value={s.value}>
                    {s.label}
                  </option>
                ))}
              </select>
              <p className="mt-1 text-xs text-muted-foreground">
                Illustrated posters change object and colours from post to post. Redraw images uses this too.
              </p>
            </div>
            <label className="flex items-start gap-2 self-center text-sm text-foreground">
              <input
                type="checkbox"
                checked={cmsImages}
                onChange={(e) => setCmsImages(e.target.checked)}
                className="mt-1"
              />
              <span>
                Store images on the website
                <span className="block text-xs text-muted-foreground">
                  Copies the cover and diagrams to the website&apos;s media library, so the site does not load
                  them from JobShout.
                </span>
              </span>
            </label>
            <label className="flex items-start gap-2 self-center text-sm text-foreground">
              <input
                type="checkbox"
                checked={publishLive}
                onChange={(e) => setPublishLive(e.target.checked)}
                className="mt-1"
              />
              <span>
                Publish live, not as drafts
                <span className="block text-xs text-muted-foreground">
                  Posts go straight to readers, with nobody pressing Publish in the CMS. Use with content rules
                  and a schedule set to file the drafts.
                </span>
              </span>
            </label>
          </fieldset>

          <fieldset className="grid gap-4 border-t border-border pt-4 sm:grid-cols-2">
            <legend className="mb-2 text-xs font-medium text-foreground">Interactive blocks</legend>
            <p className="text-xs text-muted-foreground sm:col-span-2">
              Calculators, lead forms, polls and more, built into posts as forms on the website. They go live with
              the post. A block a brief asks for is always built, or the run says why not. The website&apos;s key
              needs forms access.
            </p>
            <div>
              <label htmlFor="writer-blocks" className="text-xs text-muted-foreground">
                Add blocks of its own
              </label>
              <select
                id="writer-blocks"
                value={blockMode}
                onChange={(e) => setBlockMode(e.target.value)}
                className={inputClass}
              >
                {BLOCK_MODES.map((m) => (
                  <option key={m.value} value={m.value}>
                    {m.label}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="writer-retention" className="text-xs text-muted-foreground">
                Keep responses for (days)
              </label>
              <input
                id="writer-retention"
                type="number"
                min={1}
                max={3650}
                value={retentionDays}
                onChange={(e) => setRetentionDays(e.target.value)}
                placeholder="730 (two years)"
                className={inputClass}
              />
            </div>
            <div className="sm:col-span-2">
              <span className="text-xs text-muted-foreground">Kinds it may add on its own (none ticked is any)</span>
              <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
                {BLOCK_KINDS.map((k) => (
                  <label key={k.value} className="flex items-center gap-1.5 text-sm text-foreground">
                    <input
                      type="checkbox"
                      checked={blockKinds.includes(k.value)}
                      onChange={(e) => setBlockKinds(toggle(blockKinds, k.value, e.target.checked))}
                    />
                    {k.label}
                  </label>
                ))}
              </div>
            </div>
            <div className="sm:col-span-2">
              <span className="text-xs text-muted-foreground">What a lead or booking form asks for</span>
              <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
                {LEAD_FIELDS.map((f) => (
                  <label key={f.value} className="flex items-center gap-1.5 text-sm text-foreground">
                    <input
                      type="checkbox"
                      checked={leadFields.includes(f.value)}
                      onChange={(e) => setLeadFields(toggle(leadFields, f.value, e.target.checked))}
                    />
                    {f.label}
                  </label>
                ))}
              </div>
              <p className="mt-1 text-xs text-muted-foreground">
                Without email or phone, email is asked for too. Nothing sensitive (dates of birth, ID numbers, bank
                or health details) is ever asked.
              </p>
            </div>
            <div className="sm:col-span-2">
              <label htmlFor="writer-privacy" className="text-xs text-muted-foreground">
                Privacy notice address
              </label>
              <input
                id="writer-privacy"
                type="url"
                value={privacyURL}
                onChange={(e) => setPrivacyURL(e.target.value)}
                placeholder="https://www.example.co.uk/privacy"
                className={inputClass}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                Needed before any block can collect contact details: every such block links to it.
              </p>
            </div>
            <div className="sm:col-span-2">
              <label htmlFor="writer-consent" className="text-xs text-muted-foreground">
                Marketing consent wording
              </label>
              <textarea
                id="writer-consent"
                rows={2}
                value={consentText}
                onChange={(e) => setConsentText(e.target.value)}
                placeholder="Send me occasional emails with news and offers. I can unsubscribe at any time."
                className={inputClass}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                A separate box the reader ticks themselves; it is never ticked for them.
              </p>
            </div>
            <div className="sm:col-span-2">
              <label htmlFor="writer-disclaimer" className="text-xs text-muted-foreground">
                Disclaimer
              </label>
              <textarea
                id="writer-disclaimer"
                rows={2}
                value={disclaimer}
                onChange={(e) => setDisclaimer(e.target.value)}
                placeholder="This is general information, not financial advice. Speak to an adviser about your own situation."
                className={inputClass}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                Shown in every block and at the end of every post.
              </p>
            </div>
          </fieldset>

          {addingSite && (
            <AddWebsiteForm
              takenNames={(destinations ?? []).map((d) => d.name.toLowerCase())}
              onSaved={(name) => {
                setDestination(name);
                setAddingSite(false);
                save(name);
              }}
              onCancel={() => setAddingSite(false)}
            />
          )}

          <div className="flex flex-wrap items-end justify-between gap-3 border-t border-border pt-4">
            <div className="flex items-end gap-2">
              <div>
                <label htmlFor="clone-name" className="text-xs text-muted-foreground">
                  Clone for another website or project
                </label>
                <input
                  id="clone-name"
                  value={cloneName}
                  onChange={(e) => setCloneName(e.target.value)}
                  placeholder="e.g. Workstation Blog Writer"
                  className={inputClass}
                />
              </div>
              <button
                type="button"
                onClick={clone}
                disabled={!cloneName.trim() || cloning}
                className="inline-flex items-center gap-2 rounded-md border border-border px-3 py-2 text-sm text-foreground transition-colors hover:bg-muted disabled:opacity-50"
              >
                {cloning ? <Loader2 className="h-4 w-4 animate-spin" /> : <Copy className="h-4 w-4" />}
                Clone
              </button>
            </div>
            <button
              type="button"
              onClick={() => save()}
              disabled={update.isPending}
              className="inline-flex items-center gap-2 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90 disabled:opacity-50"
            >
              {update.isPending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
              Save settings
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
