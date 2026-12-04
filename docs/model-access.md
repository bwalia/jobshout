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
Claude `*opus*` and `*fable*` need `pro_plus`; Ollama and the workstation (mflux) are free.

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
runs on self-hosted Ollama, which uses no paid key.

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
(`pro=price_…,pro_plus=price_…`). Point a Stripe webhook at
`https://<host>/api/v1/billing/stripe/webhook` for `checkout.session.completed`
and `customer.subscription.created|updated|deleted`. A subscription becomes
active only from a verified webhook; the checkout return page only says it is
activating. Platform admins can also set a plan by hand.
