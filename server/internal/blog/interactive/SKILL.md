<!-- A copy of bwalia/opsapi skills/opsapi-interactive-content/SKILL.md (OpsAPI 1.0.563 + opsapi#1146). The Article
     Writer designs blocks by it (internal/blog/tool.go): when the skill changes,
     copy it here again, and keep block_rules.go's checks in step with it. -->

---
name: opsapi-interactive-content
description: >-
  Build interactive blog posts in OpsAPI: an article with live blocks in it (a calculator with sliders, results,
  bars and charts; a quiz scored on the server; a poll with public results; a survey or NPS question; a chart of
  sourced figures; a gated download; a newsletter sign-up; a booking request; a "which suits me" recommendation;
  a lead form; automatic rate alerts), plus an FAQ and sources. Each block is an OpsAPI form built with
  create_form, proved with test_form, and placed in the post with its embed_html; never your own HTML, script or
  iframe. Use this skill whenever an article would be better with something the reader can use or answer: "how
  much can I borrow", "what will it cost", "am I eligible", "test yourself", "what do readers think", "which
  suits me", "download the checklist", a calculator, quiz, poll, survey, chart, sign-up or lead form inside a
  post, or the task mentions create_form, update_form, test_form, embed_html, content_meta, publish_embeds,
  EMBED_NOT_READY or an OpsAPI form. For plain posts and pages, and for showing content on a website, use the
  opsapi-content skill.
---

# Interactive posts in OpsAPI

An interactive post is an ordinary OpsAPI blog post with one or more **blocks** in it. Each block is an **OpsAPI
form**: you describe its questions, sums, charts and sentences as data (JSON), and OpsAPI's own renderer draws
it, works it out live in the reader's browser, and works it out **again on the server** whenever someone sends
it. You never write HTML for a block, never JavaScript, never an iframe. That is the point: a block built from
data cannot be turned into something harmful by a bad source or a bad prompt, the numbers a reader is emailed
are always the server's own, and a quiz's answers never reach the page before the reader sends.

| Piece | What it is | Made with |
|---|---|---|
| A block | a form: questions, calculations, results, charts, polls, a download | `create_form` (with `kind`), `update_form` |
| Proof it's right | worked examples from your sources, run on the server | `test_form` |
| The article | a post whose HTML holds each block's `embed_html` where it should appear | `create_post` |
| FAQ and sources | `content_meta` on the post; the website shows them and the FAQ's search data | `create_post`, `update_post` |
| Going live | a **person** publishes the post and its blocks together | the dashboard's **Publish both** |

Read the reference you need, when you need it:
[form-fields.md](references/form-fields.md) (every field type, block and setting) ·
[formulas.md](references/formulas.md) (the formula language and number formats) ·
[alerts-and-remember.md](references/alerts-and-remember.md) (rate alerts, remember on this device, sharing) ·
[website-embed.md](references/website-embed.md) (how a website shows these posts) ·
[rest.md](references/rest.md) (the same work without MCP).

Complete, tested blocks to copy from, one per kind (`examples/`): [btl-borrowing](examples/btl-borrowing.json)
(calculator) · [quiz](examples/quiz.json) · [poll](examples/poll.json) · [survey](examples/survey.json) ·
[chart](examples/chart.json) · [download](examples/download.json) · [newsletter](examples/newsletter.json) ·
[booking](examples/booking.json) · [recommendation](examples/recommendation.json) · [lead](examples/lead.json).
Each file holds `create_form`'s arguments and, where there is something to work out, `test_form`'s cases.

## Before you start

- **Tools.** The OpsAPI MCP server, 0.5.0 or later (`create_form` takes `kind`; on 0.4.x put `kind` in
  `settings`), with `create_form`, `update_form`, `get_form`, `list_forms`, `test_form` and
  `create_post`/`update_post` with `content_meta`. Setup is in the opsapi-content skill. Without MCP, use the
  REST calls in [references/rest.md](references/rest.md).
- **A key with the "Interactive website content" preset**: `{"cms":["read","create","update"],
  "forms":["read","create","update"]}`. A person makes it in the dashboard (avatar menu → My API keys → Create
  key). A "Website content" key can write posts but not blocks. Nothing here can delete.
- **An older server.** Polls, quizzes, NPS, country, charts, pictures, links and downloads need a server that
  answers `GET /api/v2/forms/capabilities`. If `create_form` says `unknown type 'nps'` (or `'chart'`, …), the
  server is older: leave that block out, build the rest, and tell the person.
- **Sources.** Every figure a block uses or shows (a rate, a threshold, an allowance, a price, a chart's
  points) must come from a source you can name, with the date you checked it. No source, no figure: ask, or
  leave the block out.

## When a post should have a block, and which

Add a block when it does something the text can't: the reader's **own numbers or situation change the answer**,
they can **check what they learned**, or they want to **say what they think** or **take the next step**. One
block per job; most posts need one, a long guide two or three (at most 10). Don't add one to news, opinion or a
list of tips just to have one. A block that only restates the article is noise.

| The reader wants to… | kind | Start from |
|---|---|---|
| work out their own number ("how much can I borrow") | `calculator` | btl-borrowing |
| see figures or a trend; see how a result moves as one number changes | `chart` | chart |
| check they understood | `quiz` | quiz |
| say what they think, and see what others think | `poll` | poll |
| tell you how useful the post was | `survey` | survey |
| know which option suits them | `recommendation` | recommendation |
| get a checklist, guide or template | `download` | download |
| hear when something changes | `newsletter` | newsletter |
| talk to someone | `lead` or `booking` | lead, booking |

Set `kind` on every block (`other` when none fits). If the same thing appears in two blocks of a post (the rent,
the price, the rate), give it the **same key** in both: a site that connects its blocks fills the second from
the first. Each block must still work alone.

## The workflow

1. **Collect the facts.** Read your sources. Write down each constant or figure (value, source, date checked)
   and two or three worked examples the sources give or that you can check by hand. These become your tests.
2. **Design the block on paper, top to bottom.** A form is worked out in one pass from the top: a field can only
   use fields **above** it. For a calculator: personalising questions → inputs (sliders, choices) → constants
   (hidden calculations) → calculations → result sentences → bars or a chart → share → "email me my numbers".
3. **`create_form`** with `title`, `description`, `kind`, `fields` and `settings`. It returns the form's `uuid`,
   its `public_id` and its **`embed_html`**. A refusal says exactly which field is wrong and why: fix it and try
   again. A big block can be built in steps: create it with the first fields, then `update_form` with
   `append_fields`.
4. **`test_form`** with at least **3 cases** for anything that works something out (a calculator, a quiz's
   score, a recommendation's sentences, a sweep's calculations), including an edge (a floor, a cap, a "no"
   path, a half-right answer). Inputs you leave out take their defaults. Give `expect` (values by key) and
   `expect_text` (words a result must contain). Use `tolerance` (e.g. 0.0001) only where your source rounded.
5. **Fix until every case passes.** When a case fails, decide which is wrong, the form or your expectation, from
   the source, never by bending the test to whatever the form says.
6. **Write the post** with `create_post` (it stays a **draft**): `content_html` is your article with each
   block's `embed_html` pasted **exactly as returned**, on its own, where it belongs (usually after the paragraph
   that sets up the question). Add `content_meta`: `faq` (the questions readers ask, answered in plain text) and
   `sources` (title, https URL, publisher, `checked_on`). Fill `excerpt`, `seo_description`, `author_name`.
7. **Report back** to the person you work for: the post's dashboard link, each block's name and kind, the
   constants and figures with their sources and dates, your test cases and that they passed, anything they must
   supply (a file to download, a picture) and anything they should check. Say plainly that the post and its
   blocks go live together when they press **Publish both**.
8. **Don't publish.** Not the post, not a form. A person approves every interactive post. Only if the person
   you work for explicitly tells you to publish it: `update_post` with `status: "published"` and
   `publish_embeds: true` (that publishes the post and its draft blocks in one step).

## A worked calculator

A rental yield calculator. No constants, so no sources; the sums are checked by hand.

```json
create_form {
  "title": "Rental yield calculator", "kind": "calculator",
  "description": "What a property earns in a year, before and after costs, as a share of its price.",
  "settings": { "submit": false },
  "fields": [
    { "type": "number", "key": "price", "label": "Property price", "display": "slider", "prefix": "£",
      "step": 5000, "default": 200000, "validation": { "min": 50000, "max": 2000000 } },
    { "type": "number", "key": "rent", "label": "Monthly rent", "display": "slider", "prefix": "£",
      "step": 25, "default": 950, "validation": { "min": 200, "max": 10000 } },
    { "type": "number", "key": "costs", "label": "Yearly costs, not the mortgage", "prefix": "£", "default": 1500,
      "help": "Letting agent, insurance, repairs, service charge.", "validation": { "min": 0, "max": 100000 } },
    { "type": "calculation", "key": "gross", "label": "Gross yield", "display": "stat",
      "formula": "rent * 12 / price * 100", "format": { "style": "percent", "decimals": 2 } },
    { "type": "calculation", "key": "net", "label": "Net yield, after costs",
      "formula": "(rent * 12 - costs) / price * 100", "format": { "style": "percent", "decimals": 2 } },
    { "type": "calculation", "key": "cost_share", "label": "Costs as a share of the rent", "display": "hidden",
      "formula": "costs / (rent * 12) * 100", "format": { "style": "percent", "decimals": 0 } },
    { "type": "result", "key": "costly", "tone": "warning",
      "text": "Costs take **{{cost_share}}** of your rent, so your net yield is **{{net}}**.",
      "logic": { "match": "all", "rules": [ { "field": "cost_share", "op": "gt", "value": 25 } ] } } ] }

test_form { "form_uuid": "<uuid>", "cases": [
  { "name": "the defaults: £950 on £200,000, £1,500 costs", "answers": {}, "expect": { "gross": 5.7, "net": 4.95 } },
  { "name": "heavy costs show the warning", "answers": { "costs": 4000 }, "expect": { "net": 3.7 },
    "expect_text": { "costly": "Costs take 35% of your rent, so your net yield is 3.70%." } },
  { "name": "no costs: net equals gross", "answers": { "costs": 0 }, "expect": { "gross": 5.7, "net": 5.7 } } ] }
```

A calculator with sourced constants, rate alerts and "email me my numbers" is in
[examples/btl-borrowing.json](examples/btl-borrowing.json).

## A worked quiz

Mark each right answer with `"correct": true` (or give options points with `"score"`). The server scores the
quiz when the reader presses the button; results with `"when": "after_submit"` show the score on the thank-you.

```json
create_form {
  "title": "Quiz: the buy-to-let rent test", "kind": "quiz",
  "settings": { "captcha": true, "theme": { "submit_label": "See my score" } },
  "fields": [
    { "type": "radio", "key": "cover", "label": "Most lenders want the rent to cover the interest by…",
      "required": true, "options": [ { "value": "100", "label": "100%" },
                                     { "value": "125", "label": "125%", "correct": true } ] },
    { "type": "multi_select", "key": "changes", "label": "Which change what you can borrow? Tick all that apply.",
      "required": true, "options": [ { "value": "rent", "label": "The rent", "correct": true },
                                     { "value": "tax", "label": "Your tax band", "correct": true },
                                     { "value": "door", "label": "The front door's colour" } ] },
    { "type": "result", "key": "score", "tone": "info", "when": "after_submit",
      "text": "You scored **{{quiz_score}} out of {{quiz_max}}**." } ] }

test_form { "form_uuid": "<uuid>", "cases": [
  { "name": "all right", "answers": { "cover": "125", "changes": [ "rent", "tax" ] },
    "expect": { "quiz_score": 2, "quiz_max": 2 }, "expect_text": { "score": "You scored 2 out of 2." } },
  { "name": "a box too many scores nothing for that question", "answers": { "cover": "125",
    "changes": [ "rent", "tax", "door" ] }, "expect": { "quiz_score": 1 } },
  { "name": "all wrong", "answers": { "cover": "100", "changes": [ "door" ] }, "expect": { "quiz_score": 0 } } ] }
```

## Rules for each kind

- **calculator.** Put each constant in its own **hidden calculation**, named for what it is and where it's from:
  `"label": "Average 2-year fix (Moneyfacts, 9 Nov 2026)", "formula": "5.64"`. Never bury a number from a source
  inside a longer formula. Give a slider `validation.min` and `max` that cover real cases, and a sensible `step`.
  Result sentences say what the number **means** for the reader, with the number in `**bold**`; use `logic` so
  only the sentence that applies shows. `submit: false` unless the reader can email themselves the numbers.
- **quiz.** 3 to 8 questions, each answerable from the article; no trick questions. Mark every right answer.
  Show the score with an `after_submit` result, and say where in the article each answer is. Never put the
  answers in a question's `help` or in a result that shows before sending. No personal details: a quiz needs
  none.
- **poll.** One neutral question with balanced options, `public_results: true`, a `poll_results` block (or a
  chart with `poll`), and `once: "device"`. Keep `min_votes` at 10 or more. Call the totals what they are
  ("readers who voted"), never a survey of the public. No polls about a named person or about anything on the
  "never ask" list below.
- **survey.** At most 6 questions: an `nps` question, `rating`s, choices, and an optional comment whose help says
  not to include personal details. Answers stay private (no `public_results`). `once: "device"`.
- **chart.** A chart of its own figures **must** cite them: `source: { "title", "url": "https://…",
  "checked_on": "YYYY-MM-DD" }`, and every point is copied exactly from that source (never estimated, rounded
  differently or extended). Use a `sweep` to show how a calculation moves as one number changes; a `poll` chart
  for a poll's totals. Label what the axes measure; at most 6 series; a pie or donut only for 2 to 6 parts of a
  whole, never for a trend.
- **download.** The file is the person's: ask them to upload it to the media library (Content → Media library)
  and give you its id for `settings.download.media_uuid`, or leave `download` out and ask them to choose the file
  in the form's Settings ("A file to download after sending"). Never invent an id. Ask for an email only, plus an unticked marketing box if
  they want one. Put `{{download_url}}` in the auto-reply and say the link works for 7 days.
- **newsletter.** An email and a `consent` with `"maps_to": "marketing_consent"`, `required: true`, whose `text`
  says what they'll get, how often, and that they can unsubscribe. `once: "email"`.
- **booking.** A request, never a confirmed slot: say that you'll confirm by email. Days or times as choices, then
  a name and an email; a phone number only as optional. In the auto-reply, put each choice after a label
  (`Day: {{day}}`).
- **recommendation.** A few choices, then **one result per outcome** with `logic`, written so exactly one
  recommendation shows for every combination; test the edges. Say it's guidance, not advice. `submit: false`.
- **lead.** What they need, then a name and an email; a phone number only as optional. Add a `country` with
  `"maps_to": "residence"` only when where they live changes the answer. Say who replies and when. Turning
  responses into CRM leads is the person's setting (Settings → Create records), not yours.

## Rules for every block

**Always**
- **Spam protection on every block that sends.** A block with the Send button (anything without
  `"submit": false`) has `"captcha": true` in its `settings`, so bots can't fill it in; when you change an older
  block that sends, add it too. If `create_form` or `update_form` answers `captcha needs Turnstile keys first`,
  the site's spam protection isn't set up: stop and ask the person to add Turnstile keys (Forms → Spam
  protection). Never leave `captcha` out to get past it.
- Keys are `lower_snake_case`, short and meaningful (`monthly_rent`, not `field_3`); give every field a key.
- Every question has a clear `label`, and `help` when the reader might not know what to enter.
- **A choice in a sentence shows its option's label**, and a sentence has no if/else. `{{move}}` in a result
  or an email shows the chosen option's label ("0.25-point rise", "No change"). So every option's label must
  read right in every sentence that inserts it, "No change" included: write the sentence around the label
  (`Next Bank Rate move: {{move}}.`), never around one option's wording (`after a {{move}} move` reads "after a
  No change move"), and never glue words onto it (`{{move}}-point`). Need different wording per option? Use one
  result per option, each with its own `logic`.
- On money, tax, health or legal topics, say it's **guidance, not advice** (in the block and in the post) and
  that the reader's lender, adviser or HMRC has the final word.
- A picture (`image`) has `alt` text saying what it shows. A `link` goes to a path on the site (`/pricing`) or
  one of the workspace's own sites.
- Plain British English, short sentences, no jargon without a one-line explanation.
- In a magazine-style post, use the **editorial look** as the example does: `settings.theme.look: "editorial"`, a
  `heading` per section with an `eyebrow`, a `tone` (`dark`, `teal`, `rose`) on the personalising questions, the
  number that matters and "email me my numbers", and `compare_to` on an "after" figure
  (see [form-fields.md](references/form-fields.md)).

**Never**
- Never put HTML, `<script>`, `<iframe>`, `<style>` or embed markup of your own in a post. The only markup for a
  block is its `embed_html`. API-key writes with active content are refused (`ACTIVE_CONTENT`).
- Never publish anything yourself unless explicitly told to (see step 8). Never publish a form on its own.
- Never set `close_at` or `max_submissions` on a block a post embeds: the post would show a closed block.
- **Never tick a consent box in advance**: no `default: true` on a consent, marketing or alerts question (marketing
  and alerts are refused anyway), and never word a box so that leaving it unticked means yes.
- **Never ask for** (in a question, a choice, a poll or a comment prompt):
  - special-category details: health or disability, race or ethnicity, religion or beliefs, political opinions,
    trade-union membership, sex life or sexual orientation, genetic or biometric data; nor criminal records;
  - a **date of birth** (if age changes the answer, ask for an age band: "Under 25", "25 to 54", "55 or over");
  - **ID numbers**: National Insurance, passport, driving licence, tax reference (UTR);
  - **bank details**: account number, sort code, card number.
- Never ask for more personal details than the block needs. A calculator, quiz, poll, survey, chart or
  recommendation asks for none; "email me my numbers", a download and a newsletter ask for an email only; a lead
  or booking form adds a name and, optionally, a phone number.
- Never promise WhatsApp or text alerts: alerts are email only.
- Never invent a figure, a source, a date, a file or a picture. Never copy a competitor's tool, wording or design.

## Changing a block later (a rate changed)

1. `get_form`, change the constant's calculation (or the chart's points) with `update_form` (pass
   `expected_updated_at` from `get_form`; a 409 means someone else changed it, so read it again), and update its
   label's source and date (a chart's `source.checked_on`).
2. `test_form` again with new expected values.
3. Update the post's `sources` (`checked_on`) with `update_post`.
4. Tell the person: they publish the form, then, if the block has rate alerts, press **Send rate alerts** on the
   form's Rate alerts tab (it shows who would get an email before anything is sent). You can't send alerts.

## When something fails

| You see | It means | Do this |
|---|---|---|
| `field '…': '…' must be the key of a question or calculation above it` | a formula, `{{key}}`, bar, chart or rule uses a field below it, or a key that doesn't exist | move the field up, or fix the key |
| `formula: …` (e.g. `there is no function called …`, `unexpected …`, `the formula ends early`) | the formula doesn't parse | see [formulas.md](references/formulas.md) |
| `unknown type 'nps'` (or `'chart'`, `'poll_results'`, …) | the server is older than blocks | leave that block out; tell the person |
| `captcha needs Turnstile keys first (Forms → Spam protection)` | the site's spam protection isn't set up | stop; ask the person to add Turnstile keys in Forms → Spam protection. Never drop `captcha` |
| `a slider needs validation.min and validation.max` | a slider without a range | add both |
| `a chart of its own figures needs its source { title, url, checked_on }` | a chart without its source | add the source and the date you checked it |
| `min_votes must be a whole number from 5 to 100000` | a poll's minimum is too low | 10 or more |
| `a poll needs its Send button` / `a quiz, or anything shown after sending, needs the Send button` | `submit: false` on a poll or quiz | remove `submit: false` |
| `a download is given once the form is sent: it needs a question and the Send button` | a download on a form with nothing to send | add the email question; remove `submit: false` |
| `download must be a file in this workspace's media library` | a wrong or made-up `media_uuid` | ask the person for the file's id |
| `one response per email needs a required email question` | `once: "email"` without one | add a required email question, or use `once: "device"` |
| `the link “…” goes to …, which isn't one of this workspace's sites` | a link to another site | use a path on the site (`/pricing`) |
| `needs alt text: what the picture shows` | an `image` without `alt` | describe the picture |
| `marketing consent can't be ticked in advance` / `rate alerts: … can't be ticked in advance` | `default: true` on a consent | remove the default |
| `rate alerts: '…' must be a calculation of this form` | `watch` names an input or a missing key | watch a calculation |
| `Someone changed this form since you read it` (409) | `expected_updated_at` is out of date | `get_form`, re-apply your change |
| `test_form`: `FAIL … BAD max_loan` | the form and your expectation differ | check the source; fix the form or the expectation |
| `test_form`: `input problems: email is required` | a required question you didn't answer | fine for a sum check; ignore it |
| `EMBED_NOT_READY` (422) | a published post can't show a draft block | keep the post a draft; the person uses **Publish both** |
| `EMBED_INVALID` (400) | the embed markup was edited, or the form is another workspace's or deleted | paste the form's `embed_html` again, exactly |
| `ACTIVE_CONTENT` (400) | the post's HTML has a script, iframe, form, `on…=` or `javascript:` | remove it; use a block for anything interactive |
| `INVALID_CONTENT_META` (400) | `faq`/`sources` too long, a non-https URL, a bad date | fix what the message names |
| `FORMS_PERMISSION` (403) | the key can write posts but not publish forms | leave publishing to a person |
| 403 `required: {module: forms, …}` | the key lacks `forms` access | ask for an "Interactive website content" key |
| 429 on `test_form` | more than 60 checks a minute | wait a minute; send several cases in one call |
