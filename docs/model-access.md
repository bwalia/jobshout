# Access to built-in models

Built-in models run on JobShout's provider keys. Each can be **free** or need a
**JobShout subscription** (optionally a minimum plan). Per provider account
(Claude, OpenAI, Gemini, Grok, FLUX) every org chooses:

- **JobShout subscription** (`platform_subscription`, the default): JobShout's key, if the org's plan covers the model.
- **My own API key** (`own_key`): the org's key, whatever its plan. No charge from JobShout.

There is no fallback between the two, in either direction. Switching never deletes a saved key or cancels a subscription.

## Where it lives

| Piece | Where |
|---|---|
| Rules, plans, subscriptions, modes, keys | migration `000081_model_access` |
| Decision (`Decide`, `Service.Resolve/Gate`) | `server/internal/entitlement` |
| Text enforcement | `orgroute` `Options.Access` (env calls and chain hops to built-in providers) |
| Image enforcement | `service.ImageService` `WithAccess` (keyed clients: `imagegen.Router.KeyedClient`) |
| API | `server/internal/handler/model_access_handler.go`; routes `/model-access`, `/admin/model-access`, `/billing` |
| Stripe | `server/internal/billing` (Checkout, portal, verified webhook `POST /api/v1/billing/stripe/webhook`) |
| UI | Models & providers: `components/llm/ModelAccessSection.tsx`, `ModelAccessAdmin.tsx`; locks in `ModelPicker` and `ImageModelPicker` |

## Rules

`model_access_rules (kind, provider, model, access_type, required_plan)`. `model` is
an exact id, a glob (`*opus*`, which also matches Bedrock ids) or `*`. The most
specific rule wins; a model with no rule is free, so a removed or renamed model
never breaks an org's settings. A new model added through `<PROVIDER>_MODELS`
inherits its provider's `*` rule. Platform admins edit rules on the page.

Seeded: Claude, OpenAI, Gemini, Grok and the hosted image providers need `pro`;
Claude `*opus*` and `*fable*` need `pro_plus`; JobShout's self-hosted models
(Ollama text, mflux images) need `basic` (migration 000083), which Pro and Pro
Plus include. Self-hosted models have no own-key option.

## The two modes

- **My own API key** is strict everywhere (int, test, acc, prod) and for
  everyone, internal orgs included: the org's saved key or nothing. No key, or
  a rejected key, refuses the call (403 `OWN_KEY_MISSING` / `OWN_KEY_INVALID`).
  It never falls back to a JobShout key: not through the image fallback order,
  not through Claude-directed art's renderers (each paints only on a key its
  own provider's mode allows), not through the Ollama fallback.
- **JobShout subscription** runs on JobShout's keys: for an internal org
  (a member's email in `PLATFORM_ADMIN_EMAILS`), or with an active
  subscription meeting the model's plan; otherwise 402
  `SUBSCRIPTION_REQUIRED` / `PLAN_UPGRADE_REQUIRED`. The internal bypass
  exists only here.

When an org's access state cannot be read, the call is refused rather than
run on a JobShout key. A call with no org is the server's own (health checks,
discovery) and runs on JobShout's keys.

## Enforcement

`MODEL_ACCESS_ENFORCE` (chart `modelAccess.enforce`) governs the
**subscription** check only:

- `off`: subscription denials are not applied (prod today).
- `log`: they are logged and the call still runs on JobShout's key (int, test, acc today).
- `on`: they are refused.

Every call logs one line, `entitlement: model access`, with `env`, `org_id`,
`user_id`, `internal`, `provider`, `model`, `access_mode`, `key_source` and
`outcome` (never the key). A line with an empty `org_id` for a customer
feature is a call that lost its org: attach it (`tools.WithOrg`).

The org is found from `orgroute.WithOrg`, `tools.WithOrg`, the trace label or
the signed-in user's request. Background runs (meta-leads, Linux patching,
courses, task runs, workflows, WAF lab) attach their run's org. Embeddings go
through the check too (on the org's own OpenAI key in own-key mode). Alt-text
runs on self-hosted Ollama. Scheduled tasks run under their schedule's org.
The chat's own model is built outside the router and is checked by its own
wrapper (`gateChat`); a refused chat turn is not retried on the fallback
model. A call with no org is the server's own and is not checked: the access
log line has an empty `org_id`, so one that lost its org shows up there.

Usage rows (`usage_records`, `generated_images`) carry `key_source`
(`platform` / `customer`); only platform usage should count toward limits.

## Keys

Org keys are sealed with `SECRETS_ENCRYPTION_KEY` (secretbox), never logged,
and never returned: the API shows `key_last4` only. *Test connection* makes a
16-token call (FLUX: the credits endpoint) and stores `valid` / `invalid` /
`unchecked` with the provider's error. A 401-style error on a real call marks
the key `invalid`.

## Stripe

Set in Vault `jobshout/<ring>/billing`: `STRIPE_SECRET_KEY`,
`STRIPE_WEBHOOK_SECRET`, `PLATFORM_ADMIN_EMAILS`. Set `modelAccess.stripePrices`
(`basic=price_…,pro=price_…,pro_plus=price_…`). Point a Stripe webhook at
`https://<host>/api/v1/billing/stripe/webhook` for `checkout.session.completed`
and `customer.subscription.created|updated|deleted`. A subscription becomes
active only from a verified webhook; the checkout return page only says it is
activating. Platform admins can also set a plan by hand.

## Plan limits

Each plan has a monthly allowance per scope of models on JobShout's key
(table `plan_limits`, seeded by migration 000082). Calls count, not tokens,
per calendar month (UTC): text from `usage_records`, images from
`generated_images`, both where `key_source = 'platform'`. The most specific
scope wins: a provider before `*`, then an exact model, the longest pattern,
`*`.

| Plan     | Text (per provider) | Opus / Fable | Images |
|----------|---------------------|--------------|--------|
| Pro      | 1,000               | (not in plan) | 100   |
| Pro Plus | 3,000               | 300 each      | 300   |

JobShout's self-hosted models (migration 000083; `0` means unlimited):

|                                  | Self-hosted text | Self-hosted images |
|----------------------------------|------------------|--------------------|
| No subscription (free allowance) | 50               | 10                 |
| Basic                            | 2,000            | 200                |
| Pro                              | 5,000            | 500                |
| Pro Plus                         | unlimited        | unlimited          |

The free allowance is plan `free` (inactive, never sold). Only a model a
`free` row covers has one; used up, the call is refused with
`SUBSCRIPTION_REQUIRED` (required plan `basic`) and the decision carries
`limit` and `used`. Without a subscription, the usage meters show the free
allowance.

Own keys and internal orgs have no limit. A count that cannot be read lets the
call through (the limit is fair use, not access control). Used up, the call is
refused with `PLAN_LIMIT_REACHED` (402) carrying `limit`, `used` and
`reset_at`, under the same enforcement mode as the rest. Counts are cached for
30 seconds. `GET /api/v1/model-access/usage` returns the meters.

## When a model call fails

`internal/modelerr` turns any failure into a code and a plain message. The raw
provider error is logged on the server and never returned.

| Code | Meaning |
|------|---------|
| `PLAN_LIMIT_REACHED` | This month's allowance in the plan is used up (`reset_at`). |
| `PROVIDER_QUOTA_EXCEEDED` | The provider account is out of credit. `own_key: true` = the org's own account. |
| `RATE_LIMITED` | The provider is busy; `retry_after_seconds` when known. |
| `MODEL_UNAVAILABLE` | Outage, timeout, or the provider is not set up here. |
| `CONTENT_BLOCKED` | An image provider declined the prompt. |
| `OWN_KEY_INVALID`, `SUBSCRIPTION_REQUIRED`, ... | Access denials, as before. |

A passing rate limit is retried once, after the provider's Retry-After (at
most 5 s), in `orgroute`. A quota that needs paying is not retried.

`GET /api/v1/models/available-alternatives?kind=&provider=&model=&code=&limit=`
lists up to `limit` (default 3) models of the same kind the org can use now:
own-key providers only with a valid key, platform models only where JobShout
has a key, the plan includes them and the allowance is not used up. After a
provider-wide failure (rate limit, quota, outage, bad key) that provider's
other models are left out. Order follows `MODEL_TIERS`
(`tier=glob|glob;...`, best first; chart `ai.modelTiers`): the closest tier
first, a better model before a weaker one. Nothing switches by itself; the
client offers the list.

## Chat on a chosen model

`POST /chat/sessions/{id}/messages[/stream]` accepts `provider` and `model`.
The turn then runs on that model through the access check, with no fallback
to the chat's own model. A failure ends the turn with an `error` event whose
`model_error` carries the code above.

## Grok

xAI Grok uses the OpenAI-compatible client (`https://api.x.ai`). Its models
come from `GROK_DEFAULT_MODEL` / `GROK_MODELS` (chart `ai.grokModel` /
`ai.grokModels`). Without `GROK_API_KEY` (or `XAI_API_KEY`) in Vault, Grok is
listed for orgs on their own xAI key only, and is never offered as an
alternative on JobShout's key.

## Claude on AWS Bedrock

A provider of its own (`bedrock`) beside Claude on Anthropic's API: the same
Claude client pointed at Bedrock's Anthropic Messages endpoint in eu-west-2,
with a Bedrock API key and `eu.anthropic.*` inference-profile ids. Registered
when `BEDROCK_API_KEY` is set; models are `ai.bedrockModel` /
`ai.bedrockModels` (`BEDROCK_DEFAULT_MODEL` / `BEDROCK_MODELS`). Only models
the AWS account has enabled answer (Haiku 4.5 today).

- Access (migration 000084): subscription, Pro; 1,000 calls a month on Pro,
  3,000 on Pro Plus. No own-key option: it is not a key account, so an org's
  Claude own-key mode never applies to it.
- Keys: prod reads its Bedrock key, still `CLAUDE_API_KEY` in
  `jobshout/prod/llm`, as `BEDROCK_API_KEY` (`jobshout-llm-bedrock`). Other
  rings: add `BEDROCK_API_KEY` to `jobshout/<ring>/llm` and restart
  `jobshout-api`; without it the provider is not offered.

