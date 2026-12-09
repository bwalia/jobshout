<!-- A copy of bwalia/opsapi skills/opsapi-interactive-content/references/form-fields.md. The Article
     Writer designs calculators by it (internal/blog/tool.go): when the skill changes,
     copy it here again, and keep tool.go's checks in step with it. -->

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
| `no_prefill` | `true` = a link can't answer it (`?key=value` is ignored) and it's never in a share link |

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
| `email` | | the address "email me my numbers", the auto-reply and rate alerts go to |
| `consent` | `text` (the statement) | a tick box with a full statement; never ticked in advance |

`default_from: "<calculation key>"` makes a number **start at** a calculation above it and follow it until the
reader moves it themselves: "your rate starts at today's average for the fix you picked". On the server, an
unanswered number with `default_from` takes the calculation's value too.

Other input types exist (`short_text`, `long_text`, `phone`, `url`, `date`, `time`, `multi_select`, `name`,
`address`, `hidden`, `file_upload`, `table`) but a tool in a post rarely needs them, and none of them can be used
in a formula. Don't ask for a name, phone or address unless the person you work for wants it.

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
| `when` | `always` (default) \| `returning` (only for a reader who comes back, with remembered numbers) |
| `logic` | when to show it; usually one sentence per case |

`{{key}}` may only name a number, rating, choice, yes/no or calculation. A missing value shows as "—".

### `bars`: compare 2 to 6 numbers

```json
{ "type": "bars", "key": "compare", "label": "What your rent supports",
  "items": [ { "label": "Today", "key": "max_now" }, { "label": "After the move", "key": "max_after" } ] }
```

Each `key` must be a number or a calculation above. Bars are drawn in proportion to the largest, with a text
summary for screen readers.

### `share`: "Share my numbers"

`{ "type": "share", "key": "share", "label": "Share my numbers" }`. A button that makes a link to the post with the
reader's number, choice and yes/no answers in it (never personal details, never `no_prefill` fields). Whoever
opens it sees the same numbers. On phones it opens the share sheet; elsewhere it copies the link.

## Layout

| type | properties | |
|---|---|---|
| `heading` | `label` | a section title inside the tool |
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

Never set `close_at` or `max_submissions` on a tool in a post.
