# Blog covers — unique listing images

Workstation listing cards (`/en/docs/blogs`) use each post's OpsAPI
`featured_image_url`. When that field is empty, the site used to fall back to
the same `/img/ai-agents-business-hero.jpg` for every JobShout-filed article.

## The guarantee: no post without a working featured image

OpsAPI stores `featured_image_url` verbatim (no validation, `varchar(255)`) and
the website links it as-is, so whatever JobShout sends is what readers see.
Every path that files or publishes a post therefore resolves the image first
(`blog.Runner.ensureCover`):

1. the article's recorded cover — **only if its bytes are really in image
   storage** (a recorded URL whose object is gone, or any URL not in our store,
   is not trusted);
2. otherwise a cover drawn now from the article, in the ring's
   `BLOG_COVER_STYLE` (below);
3. otherwise a fallback rendered in-process — the article's **diagram**, or if
   even that fails a branded gradient (provider `fallback`). No GPU, provider
   or network.

If none of that yields an absolute URL (e.g. `FRONTEND_BASE_URL` unset) the
post is **not filed** and the run errors: a draft is one click from going live.
Going live (`PublishPost`) sends the status and the featured image in one PUT,
so a draft filed before this existed cannot go public picture-less.

A gradient cover is recorded with provider `fallback`; redraw it with
`regenerate-cover`.

### Where covers live

Images must outlive deploys and be readable from every API replica. MinIO when
`MINIO_ENDPOINT` is set; otherwise **Postgres** (`image_blobs`, migration
000070). The pod-local directory is used only when `IMAGE_STORE_DIR` is set
explicitly (single-process laptops). Until 2026-10, prod had no MinIO and wrote
covers to each pod's disk — another reason its posts had no working image.

## How JobShout draws a cover

`BLOG_COVER_STYLE` (Helm `ai.blogCoverStyle`) picks what a cover is.

### `diagram` (default)

The article's idea drawn as a vector diagram in the house style — dark navy,
one accent, a small topic tag, no title (the site prints it under the card).
Same look as the hand-drawn covers on workstation.co.uk/en/docs/blogs.

1. The plan step returns a **`cover_scene`**: one of ten layouts plus 2–6 short
   labels in the article's own terms, an optional `stat` (only a figure a
   finding states) and an `eyebrow` tag:

   | layout | pictures | labels |
   |---|---|---|
   | `flow` | steps left → right | the steps |
   | `hub` | a core joining 4–6 things | core, then the things |
   | `loop` | stages that repeat | the stages (+ a boundary) |
   | `bars` | a number falling/rising in steps | the steps (`"caching 76"` prints 76) |
   | `versus` | one change, a good and a bad edge | good, bad |
   | `ripple` | a failure spreading | legend states |
   | `tree` | candidates, weak ones pruned | what survivors become |
   | `iceberg` | a visible effect over hidden ones | visible, then hidden |
   | `hierarchy` | a policy applied to 3 units | policy, units |
   | `threshold` | a metric drifting past its limit | distribution, score, alert, record |

2. `server/internal/blog/cover_draw.go` renders it to a 1600×900 PNG in-process
   (gg + embedded Go fonts) — no GPU, provider or network; only the image store.
3. The scene JSON is kept as the cover's prompt; provider `diagram`, model
   `scene:<layout>`.

Bars only print numbers the labels carry; otherwise they show direction with
no figures, so a cover never invents data. With no plan scene (old articles,
`regenerate-cover`) the layout is derived from title/topic/excerpt and the
labels from section headings where a layout's labels are a list of parts.

Preview every layout from real posts:

```bash
cd server && COVER_PREVIEW_DIR=/tmp/covers go test ./internal/blog -run TestDiagramCover
```

### `poster`

The same scene drawn as one familiar object in flat printed colours
(`cover_poster.go`): 1600×900, in-process, no GPU or provider. Each layout has
its own object (two for `flow` and `hub`); the object, one of eight palettes
and the background are picked from the article, so the same article always
draws the same cover and a listing does not repeat itself.

| layout | object |
|---|---|
| `flow` | tube map, notebook |
| `hub` | switchboard, sardine tin |
| `loop` | dial |
| `bars` | pencils |
| `versus` | signpost |
| `ripple` | dominoes |
| `tree` | plant |
| `iceberg` | carrot |
| `hierarchy` | hanging mobile |
| `threshold` | gauge |

A scene with fewer than two labels gets the card instead. Recorded as provider
`diagram`, model `poster:<object>`. Preview them all:

```bash
cd server && POSTER_PREVIEW_DIR=/tmp/posters go test ./internal/blog -run TestDrawPoster
```

### One writer's own style

`writer_cover_style` on a writer agent (Covers, in its settings) beats
`BLOG_COVER_STYLE` for that writer, when publishing, resending, regenerating a
cover and redrawing images. Other writers keep the server's style.

### `picture` (prod)

A cover with a picture in it (needs `BLOG_COVER_IMAGES=true`), carrying the
same `cover_scene` and eyebrow as the diagram. No title: the site prints it
under the card. The house style (deep navy, one accent from `cover_accent`) is
fixed in the prompts, so covers read as one series.

`imagegen.Letters(provider, model, need)` decides who may letter what:
`TextLabels` (a cover's or figure's labels) needs Gemini or OpenAI.

1. **A model that letters labels** — Gemini (`IMAGE_GEMINI_MODEL`, Nano Banana
   Pro by default) when `GEMINI_API_KEY` is set (image output has no free tier:
   the key needs billing), or OpenAI — draws the whole cover: one labelled
   diagram with an icon per label (`infographicPrompt`). It never falls back to
   the workstation for lettering.
   The prompt carries the scene's stat with the headline that says what it
   means ("43%" then "chose a hybrid approach").
2. **Otherwise, or when that fails, the card** (`card`, below): every word
   typeset, so nothing is misspelt. There is no ERNIE picture on a cover any
   more: it could not letter the labels, and its wordless art under the
   diagram read as clutter. With Claude registered but mflux the default, the
   router refuses to send a lettered picture to the default
   (`Router.generateOnce`), so a cover never waits minutes for ERNIE either.
   On a redraw the card replaces the old cover, and the notes say why.

### `card` (chart default)

The article's figure and point set in large type, with its trend or steps
beside them (`cover_card.go`). No image model; needs only the image store.

### In-article images

With a model that letters labels, it draws every image in the body:

- each ```` ```illustration ```` figure (`drawFigure`); when the model fails,
  the figure is its clean Go diagram — ERNIE's wordless art goes under a
  diagram only on a ring whose sole model is ERNIE;
- each Mermaid diagram (`drawDiagrams`, at most 3), from its source, in the
  figures' light house style. A diagram whose picture fails stays Mermaid.
  The picture's URL carries the source in its fragment (`#mermaid=…`, never
  sent to a server), so **Redraw images** puts it back and draws it again.
  Without a lettering model, diagrams render through mermaid.ink as before.

See [image-generation.md](./image-generation.md) for providers and rings.

## Regenerate from finished content

When a published piece has no cover (or a stale one), redraw from the article
body without re-running research/draft:

```http
POST /api/v1/blogs/articles/{articleID}/regenerate-cover
Authorization: Bearer …
Content-Type: application/json

{"sync_cms": true}
```

- Without `sync_cms`, only JobShout's `blog_articles.cover_image_url` updates.
- With `sync_cms: true` and a stored `post_uuid`, OpsAPI
  `featured_image_url` is updated too (needs `cms:update` on the key).

The regenerator derives a fresh scene from title, excerpt and body.

### Redraw all of an article's images

The article page's **Redraw images** button redraws the in-article figures and
the cover together, and updates the CMS post's body and featured image when
the article has been filed:

```http
POST /api/v1/blogs/articles/{articleID}/redraw-images
{"sync_cms": true}
```

One structured-model call reads the whole article and plans both:

- the cover: the layout whose meaning matches the article's central claim (flow
  only when the point really is a sequence of steps), labelled with the
  article's own terms. Labels that share no word with the article are dropped,
  and a stat stays only when the article states it; with fewer than two labels
  left the cover falls back to the heuristic scene;
- the one or two sections a figure teaches most in, as lists of labels, drawn
  with a lettering model if one is configured, otherwise as diagrams.

A planned figure the article does not support (copied labels, `key: value`
pairs, a bare list) is planned once more, told why. Nothing is lost when drawing
fails: the article keeps its figures if no new one is drawn — less any it does
not support — and its cover if no new one can be stored. The answer is
`{"article", "notes", "figures_drawn", "cover_redrawn"}`; the page reports
success only for what changed, and `notes` say why anything did not (no figure
fits the article, the cover is its diagram alone, a full image store, a refused
CMS update). A redraw on the workstation outlasts the page's 10-minute wait, so
the outcome is also kept on the article (`image_redraw`, migration 078) and
shown above its tabs.

## Fix coverless live posts without a JobShout article row (last resort)

Never point a post at an asset that is not deployed yet: on 2026-10-23 three
posts were pointed at `/img/blog/<slug>/cover.svg` files that did not exist and
showed broken images. The script below now refuses any URL that is not 200.


1. Add a unique SVG (or PNG) at
   `workstation-website/public/img/blog/<slug>/cover.svg`.
2. Point OpsAPI at it (absolute URL the public site can load):

```bash
# OPSAPI_BASE_URL, OPSAPI_API_KEY, OPSAPI_NAMESPACE=workstation
./scripts/backfill-blog-featured-images.sh
```

The website `BlogCard` also tries `/img/blog/{slug}/cover.svg` before the
shared hero, so listing cards recover as soon as the asset is deployed even
if CMS update lags.

## Writer / agent instructions

When cloning a writer for a site ([writer-agents.md](./writer-agents.md)):

- Covers are `picture` on the chart and fall back to `diagram`, which needs no
  image provider. In-article figures, in order: a hosted model that letters
  labels (Gemini or OpenAI) draws the full figure; otherwise a flow or hub
  figure is drawn as a vector diagram like the covers — flow and process
  figures as steps, architecture and concept figures as a hub — over a picture
  with no words when an image model is free (ERNIE repeated and misspelt the
  boxes it was asked to letter).
  Comparison figures need a lettering model (a comparison belongs in a table
  otherwise). A figure is dropped when two or more labels name something the
  article never mentions (a label's words of 4+ letters must be in it — models
  copy the prompt's example figure), when a label is over 24 characters (it
  would be cut mid-phrase to fit its box), and a list of `key: value` pairs is
  not drawn as a hub or flow. A flow cover keeps five steps, its destination last. `BLOG_COVER_IMAGES` turns on the hosted model and `picture` covers.
- Do not put image credentials in the launch schema — covers use the ring's
  image providers.
- After publishing, if the listing still shows the shared hero, call
  `regenerate-cover` with `sync_cms: true`, or run the backfill script.
