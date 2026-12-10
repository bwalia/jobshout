<!-- A copy of bwalia/opsapi skills/opsapi-interactive-content/references/form-fields.md (OpsAPI 1.0.563). The Article
     Writer designs blocks by it (internal/blog/tool.go): when the skill changes,
     copy it here again, and keep block_rules.go's checks in step with it. -->

# Form fields for interactive tools

A form is `{ title, description?, fields: [...], settings? }`. `fields` is a list, drawn and worked out **top to
bottom**: a formula, a result's `{{key}}`, a bar, a `default_from` or a logic rule may only use a field **above**
it. At most 200 fields.

## Every field

| property | meaning |
|---|---|
| `type` | one of the types below (required) |
| `key` | `lower_snake_case`, at most 40 characters, unique in the form. Always set it: formulas and results use it, and a key you didn't choose is made from the label |
| `label` | what the reader sees (at most 300). Required, except for `paragraph`, `page_break`, `result` and `bars` |
| `help` | a line under the label (at most 500) |
| `required` | `true` = must be answered before sending (inputs only) |
| `width` | `"half"` puts two inputs side by side on wide screens |
| `logic` | show this field only when rules match: `{ "match": "all" \| "any", "rules": [ { "field", "op", "value" } ] }` (up to 10 rules) |
| `no_prefill` | `true` = a link can't answer it (`?key=value` is ignored), it's never in a share link, and blocks on one page never share it |
| `maps_to` | puts the answer on the record the form creates: `phone`, `company`, `job_title`, `address`, `notes`, `marketing_consent`, or `residence` (where the person lives: on a single choice or a `country`) |

A hidden field is never required, and the server drops its answer.

**Logic operators:** `eq`, `neq`, `in`/`not_in` (choices; `value` is a list), `gt`, `lt`, `gte`, `lte` (numbers,
ratings, dates, calculations), `filled`, `empty`, `contains` (text). A rule may read an input above it or a
calculation above it, so "show this sentence when the shortfall is above £0" is
`{ "field": "shortfall", "op": "gt", "value": 0 }`.

## Inputs a tool uses

| type | extra properties | notes |
|---|---|---|
| `number` | `validation: { min, max, integer }`, `display: "input" \| "slider"`, `step`, `prefix`, `suffix`, `default`, `default_from` | a slider needs `min` and `max`. `prefix`/`suffix` (at most 8 characters each) are shown around the value: `"£"`, `"%"`, `" years"`. `step` is how far the slider moves |
| `radio` / `single_select` | `options`, `display: "list" \| "cards" \| "buttons"`, `default` | `buttons` = a segmented row (best for 2 to 5 short choices). Options are `{ "value", "label" }` (or plain strings). `default` is an option's `value` |
| `boolean` | `default` | a yes/no tick box |
| `rating` | `scale: 5 \| 10` | |
| `nps` | `low_label`, `high_label` (at most 60 each) | "How likely are you to recommend…?", 0 to 10. Without labels the page shows its own ("Not at all likely", "Extremely likely") |
| `multi_select` | `options`, `validation: { min_selected, max_selected }` | tick boxes; a quiz question can have several right answers |
| `country` | `maps_to: "residence"` | a country list in the page's language; kept as a 2-letter code (`GB`), shown as its name |
| `email` | | the address "email me my numbers", the auto-reply and rate alerts go to |
| `consent` | `text` (the statement) | a tick box with a full statement; never ticked in advance |

`default_from: "<calculation key>"` makes a number **start at** a calculation above it and follow it until the
reader moves it themselves: "your rate starts at today's average for the fix you picked". On the server, an
unanswered number with `default_from` takes the calculation's value too.

Other input types exist (`short_text`, `long_text`, `phone`, `url`, `date`, `time`, `name`, `address`, `hidden`,
`file_upload`, `table`) but a block in a post rarely needs them, and none of them can be used in a formula. Don't
ask for a name, phone or address unless the block needs it (a lead or booking form) or the person you work for
wants it.

**Marketing consent:** a `boolean` or `consent` with `"maps_to": "marketing_consent"` records the reader's
agreement to marketing on their contact record. It can't have `default: true`, and a link can never answer it.

## Calculator fields

### `calculation`: a number (or yes/no) worked out from fields above

```json
{ "type": "calculation", "key": "max_loan", "label": "Your rent supports",
  "formula": "rent * 12 / ((icr / 100) * stress / 100)",
  "format": { "style": "currency", "currency": "GBP", "decimals": 0 },
  "display": "stat" }
```

| property | values |
|---|---|
| `formula` | see [formulas.md](formulas.md) (at most 1000 characters) |
| `format` | `style`: `number` (default) \| `currency` \| `percent`; `currency`: a 3-letter code (default `GBP`); `decimals`: 0–6 (defaults: number 2, currency 0, percent 2) |
| `display` | `value` (default: a labelled line) \| `stat` (a big headline figure) \| `hidden` (worked out, used by others, not shown) |
| `compare_to` | editorial look: the key of a number or calculation above to compare with. The figure turns rose when it's worse and teal when it's better |
| `better` | with `compare_to`: `higher` (default) \| `lower` (a deposit, a cost) |
| `logic` | like any field |

`percent` shows the number as it is: a value of `5.64` shows as `5.64%`. Keep rates as percentages (5.64) and
divide by 100 in the formula where you need a fraction.

**Constants** are hidden calculations whose formula is just the number, labelled with the source and date:
`{ "type": "calculation", "key": "pa", "label": "Personal Allowance 2026-27 (GOV.UK, checked 1 Dec 2026)",
"display": "hidden", "formula": "12570" }`.

### `result`: a sentence about the numbers

```json
{ "type": "result", "key": "short", "tone": "warning",
  "text": "You're **{{shortfall}}** a month short. Bring the loan down or find more rent.",
  "logic": { "match": "all", "rules": [ { "field": "shortfall", "op": "gt", "value": 0.5 } ] } }
```

| property | values |
|---|---|
| `text` | plain text, at most 2000 characters. `{{key}}` puts in a field above it, formatted as the reader sees it (a choice shows its label, a calculation its format, a number its `prefix`/`suffix`: write `at {{rate}}`, not `at {{rate}}%`). `{{was.key}}` = its value at the reader's last visit (see [alerts-and-remember.md](alerts-and-remember.md)). `**bold**` is the only formatting; everything else is shown as typed |
| `tone` | `neutral` (default) \| `info` \| `good` \| `warning` \| `bad` (colour and icon) |
| `when` | `always` (default) \| `returning` (only for a reader who comes back, with remembered numbers) \| `after_submit` (worked out by the server once the reader sends, shown on the thank-you; may use `{{quiz_score}}` and `{{quiz_max}}`) |
| `logic` | when to show it; usually one sentence per case |

`{{key}}` may only name a number, rating, choice, yes/no or calculation. A missing value shows as "—". A
`calculation` can also have `when: "after_submit"` (a quiz's band, a score as a percentage).

A choice shows its option's **label**, and there is no if/else, so each label must read right in every
sentence that inserts it, for every option ("No change" too). Write the sentence around the label:
`Next Bank Rate move: {{move}}.`, not `after a {{move}} move` ("after a No change move") or `{{move}}-point`.
The same goes for an auto-reply or alert email.

### `bars`: compare 2 to 6 numbers

```json
{ "type": "bars", "key": "compare", "label": "What your rent supports",
  "items": [ { "label": "Today", "key": "max_now" }, { "label": "After the move", "key": "max_after" } ] }
```

Each `key` must be a number or a calculation above. Bars are drawn in proportion to the largest, with a text
summary for screen readers. In the editorial look, two items make a gauge: the first is what there is (your
rent), the second the line it should reach (the rent the lender needs); the gap shows as a shortfall or as spare.

### `share`: "Share my numbers"

`{ "type": "share", "key": "share", "label": "Share my numbers" }`. A button that makes a link to the post with the
reader's number, choice and yes/no answers in it (never personal details, never `no_prefill` fields). Whoever
opens it sees the same numbers. On phones it opens the share sheet; elsewhere it copies the link.

## Blocks: polls, quizzes, charts, pictures, links

### A poll

Add `public_results: true` to a `radio`, `single_select`, `multi_select`, `rating` or `nps` question, and a
`poll_results` block below it to draw the totals:

```json
{ "type": "radio", "key": "next_move", "label": "At its next decision, the Bank of England will…", "required": true,
  "public_results": true, "min_votes": 10,
  "options": [ { "value": "cut", "label": "Cut Bank Rate" }, { "value": "hold", "label": "Keep it the same" } ] },
{ "type": "poll_results", "key": "next_move_results", "label": "What readers think", "field": "next_move" }
```

| property | values |
|---|---|
| `public_results` | `true`: anyone can see the totals (each option's count and percent; a rating's average; an NPS score) |
| `min_votes` | totals show once this many people have answered (at least 5, default 10). Below it, only the number of votes |
| `field` | (`poll_results`) the poll question above it |
| `show` | (`poll_results`) `after_answer` (default: once the reader has voted) \| `always` |

A poll needs the Send button. Don't make a confidential form a poll. A `multi_select` poll counts people, so its
percents can add up to more than 100.

### A quiz

Mark the right answers on a `radio`, `single_select` or `multi_select` question with `"correct": true`, or give
each option points with `"score": 2`. The server works out `quiz_score` and `quiz_max` when the reader sends;
results with `"when": "after_submit"` show them on the thank-you:

```json
{ "type": "radio", "key": "cover", "label": "Most lenders want the rent to cover the interest by…", "required": true,
  "options": [ { "value": "100", "label": "100%" }, { "value": "125", "label": "125%", "correct": true } ] },
{ "type": "result", "key": "score", "when": "after_submit", "text": "You scored **{{quiz_score}} out of {{quiz_max}}**." }
```

Tick boxes marked only `correct` score 1 when exactly the right ones are ticked. A question the reader wasn't shown
counts for neither. The right answers, the points and the after-submit results never reach the page before the
reader sends. A quiz needs the Send button. `test_form` gives the score too (`expect: { "quiz_score": 3 }`).

### `chart`

Three kinds, each `line`, `bar` (across), `column` (up), `area`, `pie` or `donut`, at most 6 series:

| chart of | properties |
|---|---|
| its own figures | `series: [ { "label", "points": [ { "x": "Mar 2024", "y": 5.25 } ] } ]` (1 to 200 points; `x` a label or a number) and **`source: { "title", "url": "https://…", "checked_on": "YYYY-MM-DD" }`**, which is required: a chart says where its figures come from and when they were checked |
| a sweep | `sweep: { "input": "<number question above>", "from", "to", "step" }` and `series: [ { "label", "key": "<calculation above>" } ]`: each calculation worked out as the input goes from `from` to `to` (at most 200 steps), with the reader's other answers. Not a pie or donut |
| a poll's totals | `poll: "<a question above with public_results>"`, `show` like `poll_results`. A bar, column, pie or donut |

Also `label` (the title), `x_label`, `y_label` (at most 60 each) and `format` (as a calculation's: `percent`,
`currency`). A pie or donut is one series of 2 to 6 slices, none below 0. The page adds a table of the figures
for screen readers, and the source line under the chart.

### `image` and `link`

| type | properties | |
|---|---|---|
| `image` | `media_uuid`, `alt` (required: what the picture shows), `caption` | a picture from the workspace's media library (ask the person for its id, or `upload_image`). Any other address is ignored |
| `link` | `label`, `url`, `display: "button" \| "text"` | `url` is a path on the site the block is in (`/pricing`) or `https://` on one of the workspace's own sites. It opens in the whole window |

A form of only charts, pictures, links and text has nothing to send: it shows no Send button and takes no responses.

## Layout

| type | properties | |
|---|---|---|
| `heading` | `label`, `help`, `eyebrow`, `tone` | a section title inside the tool. In the editorial look it starts a card: `eyebrow` is a short line above the title (at most 80), `help` the bold lead under it, and `tone` colours the card: `dark` \| `teal` \| `rose` (left out: white) |
| `paragraph` | `text` (plain, at most 5000) | a short note: what the tool assumes, "guidance, not advice" |
| `page_break` | `label` (optional) | splits the form into steps. A calculator is best on one page |

## Settings a tool uses

| setting | meaning |
|---|---|
| `language` | `en` (default), `de`, `fr`, `nl`, `et`: the tool's own words and number format. Your labels stay as written |
| `submit` | `false` = a pure tool with no Send button (and no email). Default: there is a Send button |
| `remember` | `true` offers "Remember my numbers on this device" (see [alerts-and-remember.md](alerts-and-remember.md)) |
| `alerts` | automatic rate alerts (see [alerts-and-remember.md](alerts-and-remember.md)) |
| `auto_reply` | `{ "enabled": true, "subject", "body" }`: the email the reader gets when they send. `{{key}}` fills in their answers and calculations, formatted, and a result's key its sentence |
| `theme` | `primary_color` and `text_color` (`#rrggbb`), `background`, `font` (`system` \| `serif` \| `rounded`), `radius` (0–24), `submit_label` (the Send button's words, at most 40) |
| `kind` | what the block is: `lead`, `calculator`, `quiz`, `poll`, `survey`, `chart`, `download`, `newsletter`, `booking`, `recommendation` or `other`. Always set it (`create_form`'s `kind`) |
| `template` | `true`: kept as a starting point for new forms (a person's choice; don't set it) |
| `once` | `device` = one response per device (polls, surveys) \| `email` = one per email address (needs a required email question) |
| `download` | `{ "media_uuid" }`: a file from the workspace's media library (a PDF stays private). Once the reader sends, the thank-you has a download button and `{{download_url}}` in the auto-reply is the same link. It works for 7 days. Needs a question and the Send button |

Never set `close_at` or `max_submissions` on a tool in a post.

**The editorial look**: `"theme": { "look": "editorial", "eyebrow": "Calculator" }`. `look` is `editorial` or left
out (anything else is the default look); `eyebrow` is a short line above the tool's title (at most 80). It draws
the tool like a magazine's calculator: each `heading` starts a card, sliders show their figure beside the label,
`buttons` choices become chips, `stat` calculations become big figures (compared with `compare_to`) and two
`bars` a gauge. A good shape: a `dark` section of personalising questions, white sections of inputs and results,
a `teal` section for the number that matters and a `rose` section for "email me my numbers" (its Send button
joins that card). The fields work the same in both looks.
