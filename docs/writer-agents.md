# Writer agents per website — configure, don't code

One Article Writer pipeline serves every website. A new site or style is a
**clone** of the Article Writer with its own settings. No Go code, no deploy.

## Set one up (on int first)

1. **Website.** Add an `opsapi` integration to the org, named for the site —
   in **Settings → Integrations** (org admins), or over the API:

   ```json
   POST /api/v1/integrations
   {
     "name": "Workstation Website",
     "provider": "opsapi",
     "base_url": "https://int-opsapi.workstation.co.uk",
     "credentials": { "api_key": "opsk_…" },
     "config": { "namespace_slug": "workstation" }
   }
   ```

   Mint the key with `scripts/opsapi-api-key.sh` (scope `cms` create/update/read
   on that namespace). A writer that adds calculators (`writer_interactive`)
   also needs `forms` read/create/update: make that key in the website's
   dashboard instead (avatar menu → My API keys → "Interactive website
   content" preset). Each ring has its own integration of the same name,
   pointing at that ring's CMS with that ring's key.

2. **Clone.** Open the Article Writer → Workspace tab → *Writer settings* →
   *Clone for another website or project*, e.g. "Workstation Blog Writer".

3. **Settings** on the clone (*Writer settings*):

   | Setting | engine_config key | Example |
   |---|---|---|
   | Writing style | `writer_style` | Business + tech mix, benefits first, tips and tricks, 700–1,000 words, end with "Try this". |
   | Keywords | `writer_focus` | Agentic AI, Generative AI, FinTech, DevOps, SRE, Observability |
   | Industry | `writer_industry` | Banking, Education, HealthTech, FinTech, Tax Returns |
   | Written for | `writer_audience` | `developer`, `guide`, `technote` or `business` |
   | Website | `writer_destination` | Workstation Website |
   | Content rules | `writer_rules` | Never give investment advice. Never promise or imply a return. |
   | Byline | `writer_author` | Portfolio Lab |
   | Categories | `writer_categories` | Market insights |
   | Tags | `writer_tags` | UK property, Gulf investors |
   | Store images on the website | `writer_cms_images` | `true` |
   | Covers | `writer_cover_style` | `poster`, `card`, `diagram` or `picture`; empty follows the server |
   | Publish live, not as drafts | `writer_publish_live` | `true` |
   | Add a calculator when it helps | `writer_interactive` | `true` |

   The model is the agent's own model (Models tab), as before.

   - **Writing style** goes to the planning, drafting and expanding prompts.
   - **Content rules** go to the same prompts and also to the self-review,
     which flags every sentence that breaks one, and to the revision, which
     has to fix it. Use them for what a site may never say (a regulated
     business's compliance lines); use the style for tone.
   - **Byline** replaces the ring's `BLOG_AUTHOR_NAME` on this writer's posts.
   - **Categories** must already exist on the website (names or slugs; the
     first is the primary category). A name the website does not have fails
     Publish before any draft is filed, and the error lists the ones it has.
   - **Tags** replace the default tags (who the piece was written for, and
     its industry). Public sites show tags to readers.
   - **Publish live** files this writer's posts as published, with their
     calculators and forms, instead of as drafts. With a daily schedule set to
     file the drafts (`auto_publish`), an article reaches readers every day
     with nobody pressing Publish. It is off unless set; set content rules
     first. Resend still keeps the status of a post that already exists.

   A writer's own runs also avoid every subject it has covered in the past
   year (topics and published titles, the latest 120), on top of the org's
   last fortnight, so a website's daily writer does not repeat itself there.
   - **Store images on the website** copies the cover, the article's own
     images and its diagrams to the website's OpsAPI media library
     (`POST /api/v2/cms/media`, needs `cms:update`) and points the post at
     those copies, so the site does not load pictures from this ring or from
     mermaid.ink. Regenerate cover and Redraw images copy the new pictures
     too. The OpsAPI must have image storage (`GET /api/v2/cms/media/config`
     → `configured: true`); without it Publish fails rather than leaving the
     pictures here. Other image URLs in a post are left alone.
   - **Add a calculator when it helps** lets the writer build one tested
     calculator into an article whose reader's own numbers change the answer
     (borrowing, costs, tax, eligibility). After planning, the model designs
     it by the `opsapi-interactive-content` skill (copied into
     `server/internal/blog/interactive/`), the writer creates it as a draft
     form on the website, and runs the model's worked examples (at least 3)
     through it on the server. A form that still fails them after one repair
     round is dropped and the article is written without it; the run trace
     says why. The draft puts an `[[opsapi-tool]]` line where it goes, and the
     post's HTML gets the form's embed there. Calculators only show results:
     they take no submissions and ask for nothing personal, and their
     constants must come from the article's research. The post is always
     filed as a draft; it and its calculator go live together (**Publish
     both** in the website's dashboard, or Publish live, which sends
     `publish_embeds`). The website's key needs `forms` read, create and
     update as well as `cms` (the dashboard's "Interactive website content"
     preset). With `forms` delete too, a calculator that failed its checks is
     deleted; without it, the draft form is left in the website's Forms list
     and the run trace names it. A key without `forms` (or a website without
     the forms module) gets no calculators, and the trace says so. jobshout.com
     Insights has no calculators: the line is removed there.

   Byline, categories, tags and images are read from the writer when a run is
   filed, so fixing them applies to runs still waiting for Publish.

4. **Schedule.** Create a `blog` schedule with `agent_id` set to the clone and
   `{"trending": true, "trending_count": 1, "auto_publish": true}`.
   Trending topics come from Hacker News and arXiv only, so they suit a
   technology site. For any other kind of site, schedule runs with briefs
   (`topics` or `briefs`, each with its own context) instead of `trending`. Keywords,
   industry and reader come from the agent; a schedule that names its own wins,
   so one agent can serve several schedules.

A writer with a website files there only. It is never sent to the jobshout.com
Insights queue, which only the original Article Writer's runs reach.

### Covers (listing images)

Each article should get a unique cover from its angle and content when
`BLOG_COVER_IMAGES` is on (all rings). Publish maps it to OpsAPI
`featured_image_url`. If a live listing still shows the shared Workstation
hero, regenerate from content:

```http
POST /api/v1/blogs/articles/{articleID}/regenerate-cover
{"sync_cms": true}
```

Full procedure, backfill script, and skill: [blog-covers.md](./blog-covers.md),
`.claude/skills/blog-covers/`.

## Pick the website per article

One writer can file to several OpsAPI namespaces. **Write articles** has a
**Website** picker: the writer's own website (or this ring's CMS) by default,
then every saved `opsapi` integration as `Name — namespace`. **+ Add a
website…** saves a new one inline (org admins only), the same record as
Settings → Integrations, and selects it.

- **Over the API:** `POST /api/v1/blogs/generate` takes `"destination":
  "JobShout"` (an integration name). Task launch and chat take the same name
  as the Article Writer's `destination` field.
- **Precedence:** the launch's website, then the agent's `writer_destination`,
  then the ring's CMS (`OPSAPI_*` env). The choice is recorded on the run
  (`options.destination`), so Publish, auto-publish and Retry reach the same
  site even if the agent is repointed later.
- **File without a click:** a launch (task launch, chat, or an API key with
  the `runs` scope) can set the Article Writer's `auto_publish` value to
  `true`. The finished articles are then filed as drafts where Publish would
  file them, as a scheduled run's are. It is off unless asked; a value other
  than true/false (`1`/`0`, `yes`/`no`, `on`/`off`) fails the launch with
  `400`. Nothing goes live: a person still publishes each draft.
- **Following a run from another system:** the launch answers with the blog
  run id (`run_id`). An API key with the `runs` scope reads
  `GET /api/v1/blogs/runs/{id}` (status, article summaries, `error_message`,
  `published_at`); the same route is a 404 for another org's run.
- **Validation:** a named website that does not exist, is not active, or lacks
  its key, namespace or URL fails the launch with `400` before any writing
  starts. A website the agent names is still checked only at Publish, as before.
- **Keys:** sealed with AES-256-GCM (`SECRETS_ENCRYPTION_KEY`) in
  `integrations.credentials`. A server without that key **refuses** a new
  integration credential (`503`) rather than storing it in plaintext; rows
  saved earlier keep working, and a rename or status change still saves. The
  integrations API (org admins only) returns keys masked to the last four
  characters; `/blogs/destinations` returns only name, URL, namespace and
  `ready`. A run stores the name, never the key. A key this server cannot
  decrypt makes the website not ready instead of sending ciphertext.
- **Adding a website:** from the writer's settings (Website → **+ Add a
  website…**, saved as the writer's website) or from Write articles. The form
  asks for the **namespace first**; `GET /blogs/destinations/check` validates
  it (`400` for a bad slug or URL) and says whether the org already saved it
  on that OpsAPI. A saved namespace with a usable key is reused and no key is
  asked for; a saved one whose key is missing or unreadable asks for a new key
  (admins only); a new one asks for its key and saves it sealed. The check
  never returns a key. The server also refuses a second website for the same
  namespace and OpsAPI (`409`). The name defaults to the namespace and the URL
  to this ring's `OPSAPI_BASE_URL` (both under More options).

### Set up Workstation and JobShout (int)

1. **Mint one key per namespace**, as a namespace admin, scoped `cms`
   create/update/read only:

   ```
   OPSAPI_BASE_URL=https://int-opsapi.workstation.co.uk OPSAPI_NAMESPACE=workstation \
     OPSAPI_KEY_NAME=jobshout-blog-int ./scripts/opsapi-api-key.sh
   OPSAPI_BASE_URL=https://int-opsapi.workstation.co.uk OPSAPI_NAMESPACE=jobshout \
     OPSAPI_KEY_NAME=jobshout-blog-int ./scripts/opsapi-api-key.sh
   ```

   The key is printed once. Paste it straight into the next step; don't save
   it in a file or chat.

2. **Save each as a website**, from **Write articles → Website → + Add a
   website…** or Settings → Integrations → OpsAPI: `Workstation Website` /
   `workstation` and `JobShout` / `jobshout`, both at
   `https://int-opsapi.workstation.co.uk`. Set `SECRETS_ENCRYPTION_KEY` on the
   ring first (WSL Vault `jobshout/<ring>/core`, then restart `jobshout-api`);
   without it the form says so and the server refuses the key.

3. **Test.** Write one short article to each website, wait for it to finish,
   then **Send to Workstation Website** / **Send to JobShout**. The run should
   show *Drafted in workstation* / *Drafted in jobshout*, and the draft should
   appear in that namespace in the OpsAPI CMS. Publish the JobShout draft in
   the CMS and it appears on int jobshout.com `/insights`, which reads
   namespace `jobshout`.

Runs that pick no website behave exactly as before.

## Promote int → test → acc → prod

Export the tested agent on int (agent page → Export) and import the
`.jobshout-agent.json` on the next ring. Writer packages import **by name**:
onto the agent of that name, or as a new clone. The original Article Writer is
never overwritten by a clone. Settings travel; keys do not. The website
setting is a name, so it resolves to the importing ring's own integration.
Create that ring's integration (step 1) before the first run, and its schedule
(step 4).

## The complete guide (`writer_audience: guide`)

One search answered in full, laid out for a phone: the answer first, an
"In short" list, numbered steps, a worked number, when not to do it, a
checklist and common questions. 1,500–2,300 words.

Besides the reviewer's check, `blog/readable.go` counts what a model does not:
paragraphs over 75 words, tables over 3 columns, code lines over 64 characters,
stock phrases, lists of industries and missing sections. Those go to the
revision as named problems, and a paragraph still too long afterwards is split
between sentences. Other readers are not affected.

## Search fields

Every article's plan also writes a search phrase, title (65 characters at most)
and description (70–160, whole sentences). They are stored in
`blog_articles.seo` and sent as the post's SEO title, SEO description and
excerpt. One that does not fit is dropped, and the post uses its title or its
opening words, as older articles do.

Give a writer one industry or none. A list of industries is now treated as a
problem they share, with at most one of them used as an example.
