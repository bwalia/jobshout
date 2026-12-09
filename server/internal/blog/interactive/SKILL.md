<!-- A copy of bwalia/opsapi skills/opsapi-interactive-content/SKILL.md. The Article
     Writer designs calculators by it (internal/blog/tool.go): when the skill changes,
     copy it here again, and keep tool.go's checks in step with it. -->

---
name: opsapi-interactive-content
description: >-
  Build interactive blog posts in OpsAPI: an article with a live tool inside it (a calculator with sliders,
  results and bars, a checker, an eligibility quiz, a "send me my numbers" or lead form, automatic rate alerts),
  plus an FAQ and sources. The tool is an OpsAPI form built with create_form, proved with test_form, and placed in
  the post with its embed_html; never your own HTML, script or iframe. Use this skill whenever an article would
  be better with something the reader can use: "how much can I borrow", "what will it cost", "am I eligible",
  "compare A and B", a calculator, a tool, a quiz, a lead form or sign-up inside a post, or the task mentions
  create_form, update_form, test_form, embed_html, content_meta, publish_embeds, EMBED_NOT_READY or an OpsAPI form.
  For plain posts and pages, and for showing content on a website, use the opsapi-content skill.
---

# Interactive posts in OpsAPI

An interactive post is an ordinary OpsAPI blog post with one or more **tools** in it. Each tool is an **OpsAPI
form**: you describe its inputs, sums and result sentences as data (JSON), and OpsAPI's own renderer draws it,
works it out live in the reader's browser, and works it out **again on the server** whenever someone sends it.
You never write HTML for a tool, never JavaScript, never an iframe. That is the point: a tool built from data
cannot be turned into something harmful by a bad source or a bad prompt, and the numbers a reader is emailed are
always the server's own.

| Piece | What it is | Made with |
|---|---|---|
| The tool | a form: inputs, calculations, result sentences, bars, share, save | `create_form`, `update_form` |
| Proof it's right | worked examples from your sources, run on the server | `test_form` |
| The article | a post whose HTML holds the tool's `embed_html` where it should appear | `create_post` |
| FAQ and sources | `content_meta` on the post; the website shows them and the FAQ's search data | `create_post`, `update_post` |
| Going live | a **person** publishes the post and its tools together | the dashboard's **Publish both** |

Read the reference you need, when you need it:
[form-fields.md](references/form-fields.md) (every field type and property) ·
[formulas.md](references/formulas.md) (the formula language and number formats) ·
[alerts-and-remember.md](references/alerts-and-remember.md) (rate alerts, remember on this device, sharing) ·
[website-embed.md](references/website-embed.md) (how a website shows these posts) ·
[rest.md](references/rest.md) (the same work without MCP).
A complete, tested tool to copy from: [examples/btl-borrowing.json](examples/btl-borrowing.json).

## Before you start

- **Tools.** You need the OpsAPI MCP server (0.4.0 or later), which has `create_form`, `update_form`, `get_form`,
  `list_forms`, `test_form` and `create_post`/`update_post` with `content_meta`. Setup is in the opsapi-content
  skill. Without MCP, use the REST calls in [references/rest.md](references/rest.md).
- **A key with the "Interactive website content" preset**: `{"cms":["read","create","update"],
  "forms":["read","create","update"]}`. A person makes it in the dashboard (avatar menu → My API keys → Create
  key). A "Website content" key can write posts but not tools. Nothing here can delete.
- **Sources.** Every figure your tool uses (a rate, a threshold, an allowance, a price) must come from a source
  you can name, with the date you checked it. No source, no constant: ask, or leave the tool out.

## When a post should have a tool

Make a tool when the reader's **own numbers or situation change the answer**: borrowing, costs, tax, savings,
eligibility, "which option suits me". One tool per question the article answers; most posts need one, a long
guide two or three (at most 10). Don't make a tool for news, opinion, a list of tips, or a sum the reader can do
in their head. A tool that only restates the article is noise.

## The workflow

1. **Collect the facts.** Read your sources. Write down each constant (value, source, date checked) and two or
   three worked examples the sources give or that you can check by hand. These become your tests.
2. **Design the tool on paper, top to bottom.** A form is worked out in one pass from the top: a field can only
   use fields **above** it. A good order:
   personalising questions → inputs (sliders, choices) → constants (hidden calculations) → calculations →
   result sentences → bars → share → "email me my numbers" (email, alerts tick, marketing tick).
   Start from [examples/btl-borrowing.json](examples/btl-borrowing.json); it has every part.
3. **`create_form`** with `title`, `description`, `fields` and `settings`. It returns the form's `uuid`, its
   `public_id` and its **`embed_html`**. A refusal says exactly which field is wrong and why: fix it and try again.
   A big tool can be built in steps: create it with the first fields, then `update_form` with `append_fields`.
4. **`test_form`** with at least **3 cases** from step 1, including an edge (a floor, a cap, a "no" path). Inputs
   you leave out take their defaults. Give `expect` (values by key) and `expect_text` (words a result must
   contain). Use `tolerance` (e.g. 0.0001) only where your source rounded.
5. **Fix until every case passes.** When a case fails, decide which is wrong, the form or your expectation, from
   the source, never by bending the test to whatever the form says.
6. **Write the post** with `create_post` (it stays a **draft**): `content_html` is your article with the tool's
   `embed_html` pasted **exactly as returned**, on its own, where the tool belongs (usually after the paragraph
   that sets up the question). Add `content_meta`: `faq` (the questions readers ask, answered in plain text) and
   `sources` (title, https URL, publisher, `checked_on`). Fill `excerpt`, `seo_description`, `author_name`.
7. **Report back** to the person you work for: the post's dashboard link, each tool's name, the constants and
   their sources and dates, your test cases and that they passed, and anything they should check. Say plainly
   that the post and its tool go live together when they press **Publish both**.
8. **Don't publish.** Not the post, not the form. A person approves every interactive post. Only if the person
   you work for explicitly tells you to publish it: `update_post` with `status: "published"` and
   `publish_embeds: true` (that publishes the post and its draft tools in one step).

## Rules

**Always**
- Keys are `lower_snake_case`, short and meaningful (`monthly_rent`, not `field_3`); give every field a key.
- Every input has a clear `label`, and `help` when the reader might not know what to enter.
- Put each constant in its own **hidden calculation**, named for what it is and where it's from:
  `"label": "Average 2-year fix (Moneyfacts, 9 Nov 2026)"`, `"formula": "5.64"`. Never bury a number from a
  source inside a longer formula: a person updating the tool must find it in one place.
- Give a slider `validation.min` and `validation.max` that cover real cases, and a sensible `step`.
- Write result sentences that say what the number **means** for the reader, with the number in `**bold**`.
- Use `logic` to show only the sentence that applies (e.g. "short" vs "covered").
- On money, tax, health or legal topics, say it's **guidance, not advice** (in the tool and in the post) and
  that the reader's lender, adviser or HMRC has the final word.
- Plain British English, short sentences, no jargon without a one-line explanation.

**Never**
- Never put HTML, `<script>`, `<iframe>`, `<style>` or embed markup of your own in a post. The only markup for a
  tool is its `embed_html`. API-key writes with active content are refused (`ACTIVE_CONTENT`).
- Never publish anything yourself unless explicitly told to (see step 8). Never publish a form on its own.
- Never set `close_at` or `max_submissions` on a tool a post embeds: the post would show a closed tool.
- Never tick a consent box in advance (`default: true` on a marketing or alerts question is refused anyway).
- Never ask for more personal details than the tool needs. A calculator asks for none; "email me my numbers"
  asks for an email only. No phone number, no name, unless the person you work for asks for them.
- Never promise WhatsApp or text alerts: alerts are email only.
- Never invent a figure, a source or a date. Never copy a competitor's tool, wording or design.

## Changing a tool later (a rate changed)

1. `get_form`, change the constant's calculation with `update_form` (pass `expected_updated_at` from `get_form`;
   a 409 means someone else changed it, so read it again), update its label's source and date.
2. `test_form` again with new expected values.
3. Update the post's `sources` (`checked_on`) with `update_post`.
4. Tell the person: they publish the form, then, if the tool has rate alerts, press **Send rate alerts** on the
   form's Rate alerts tab (it shows who would get an email before anything is sent). You can't send alerts.

## When something fails

| You see | It means | Do this |
|---|---|---|
| `field '…': '…' must be the key of a question or calculation above it` | a formula, `{{key}}`, bar or rule uses a field below it, or a key that doesn't exist | move the field up, or fix the key |
| `formula: …` (e.g. `there is no function called …`, `unexpected …`, `the formula ends early`) | the formula doesn't parse | see [formulas.md](references/formulas.md) |
| `a slider needs validation.min and validation.max` | a slider without a range | add both |
| `marketing consent can't be ticked in advance` / `rate alerts: … can't be ticked in advance` | `default: true` on a consent | remove the default |
| `rate alerts: '…' must be a calculation of this form` | `watch` names an input or a missing key | watch a calculation |
| `Someone changed this form since you read it` (409) | `expected_updated_at` is out of date | `get_form`, re-apply your change |
| `test_form`: `FAIL … BAD max_loan` | the form and your expectation differ | check the source; fix the form or the expectation |
| `test_form`: `input problems: email is required` | a required question you didn't answer | fine for a sum check; ignore it |
| `EMBED_NOT_READY` (422) | a published post can't show a draft tool | keep the post a draft; the person uses **Publish both** |
| `EMBED_INVALID` (400) | the embed markup was edited, or the form is another workspace's or deleted | paste the form's `embed_html` again, exactly |
| `ACTIVE_CONTENT` (400) | the post's HTML has a script, iframe, form, `on…=` or `javascript:` | remove it; use a tool for anything interactive |
| `INVALID_CONTENT_META` (400) | `faq`/`sources` too long, a non-https URL, a bad date | fix what the message names |
| `FORMS_PERMISSION` (403) | the key can write posts but not publish forms | leave publishing to a person |
| 403 `required: {module: forms, …}` | the key lacks `forms` access | ask for an "Interactive website content" key |
| 429 on `test_form` | more than 60 checks a minute | wait a minute; send several cases in one call |
