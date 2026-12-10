<!-- A copy of bwalia/opsapi skills/opsapi-interactive-content/references/alerts-and-remember.md (OpsAPI 1.0.563). The Article
     Writer designs blocks by it (internal/blog/tool.go): when the skill changes,
     copy it here again, and keep block_rules.go's checks in step with it. -->

# Rate alerts, remembering, sharing and links

Four ways a tool keeps working for the reader after the first visit. All are optional; a good finance or
pricing tool usually has all four.

## Automatic rate alerts (`settings.alerts`)

The reader ticks "Email me when rates change what I can borrow" and sends the form. Later, when the workspace
changes a constant (a new average rate) and publishes, staff press **Send rate alerts**: OpsAPI works out every
subscriber's figure again with the new constants **and their own numbers**, and emails only those whose figure
moved enough.

```json
"settings": {
  "alerts": {
    "enabled": true,
    "consent_field": "alerts",
    "watch": "max_now",
    "min_change": 1000,
    "subject": "Rates moved: your rent now supports {{max_now}}",
    "body": "When you last checked, your rent supported {{was.max_now}}.\nWith the latest average rates it supports {{max_now}}."
  }
}
```

| property | meaning |
|---|---|
| `consent_field` | the key of a `boolean` or `consent` question in the form: ticked = subscribed. Never `default: true`; links can never answer it |
| `watch` | the key of a **calculation**: the figure whose change triggers an email |
| `min_change` | how much `watch` must move (either way) since the reader's last email; 0 = any change |
| `subject` | plain text, at most 200 characters, with `{{key}}` |
| `body` | plain text, at most 5000 characters, with `{{key}}` (the new value) and `{{was.key}}` (the value in their last email, or when they signed up) |

`{{key}}` in alerts may name only numbers, choices, yes/no and calculations. OpsAPI adds the "why you're getting
this" line, the unsubscribe link and one-click unsubscribe (RFC 8058) itself. Don't write them.

**What the form needs:** an `email` question with `required: true` (no email, no alerts) and the consent question, both near the end,
and `"submit"` not set to `false`.

**Design so alerts can fire.** OpsAPI keeps only what the reader **chose**: numbers, choices and yes/no answers
that differ from the defaults. A rate input with `default_from` pointing at a constant follows the constant
unless the reader moved it, so when staff change the constant, everyone who left the rate alone is worked out at
the new rate. If you hard-code the rate as a plain `default`, changing it later changes nobody's figure.

**What you, the agent, do:** set it up, test the `watch` calculation with `test_form`, and tell the person how
sending works. You can't send alerts and must not promise a schedule ("after every Bank of England decision")
unless the person you work for commits to it. Alerts are email only: never offer WhatsApp or text.

**What staff see:** the form's **Rate alerts** tab: subscriber count, a preview (how many would get an email, how
many are unchanged, two sample emails with addresses masked), **Send now** or a time within 30 days, and the
history of sends. Each person gets at most one email per send, even if a send is retried. Unsubscribing deletes
their subscription; deleting their response does too.

## Remember on this device (`settings.remember`)

`"remember": true` adds an unticked box, "Remember my numbers on this device". Only once the reader ticks it, the
tool keeps their numbers, choices and yes/no answers (never personal details, never `no_prefill` questions) in
the browser, on that device only; nothing is sent anywhere. "Forget my numbers" clears it.

When they come back, their numbers are put back and results with `"when": "returning"` show, so you can write a
welcome-back line with what changed since:

```json
{ "type": "result", "key": "welcome_back", "tone": "info", "when": "returning",
  "text": "Welcome back. When you last checked, your rent supported **{{was.max_now}}**. With today's average rates it supports **{{max_now}}**." }
```

`{{was.key}}` is the value at their last visit; `{{key}}` is today's, with today's constants.

## Share my numbers (`share` field)

A `share` field gives the reader a link to the post with their numbers in it: `…/blog/post?rent=1200&fix=5`.
It holds only numbers, choices and yes/no answers, and never `no_prefill` questions or personal details. The link
points at the article when the tool is embedded in it, else at the tool's own page.

## Links that fill in the tool

Any link to the post (or to the tool's own `/f/<public_id>` page) can carry answers: `?rent=1200&fix=5&tax=145`.
Use it in a newsletter ("see your numbers with a £1,200 rent") or in the article itself, as a link to the same
page with different inputs. A question with `no_prefill: true` ignores its parameter.

Which value wins when the tool opens, lowest to highest: the field's `default` (or `default_from`) → the
reader's remembered numbers → their unsent answers in this browser tab → the link's parameters.
