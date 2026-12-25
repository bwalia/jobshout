# Runbook: JobShout secrets in WSLVault

On k3s1, Ring Promoter deploys with `externalSecret.enabled=false`, so
Helm-owned `jobshout-secrets` is placeholders only and is reset every deploy.
Real credentials live in **WSLVault** (KV v2 mount `kv`) and are synced by
ESO (`ClusterSecretStore` `wslvault-backend`) into per-purpose Secrets listed
in `extraSecretRefs`. Chart values commit **paths only**, never values.

This is **WSLVault**, not HashiCorp Vault. Use the WSLVault UI or the
`wslvault` CLI — do not use the HashiCorp `vault` binary against this host.

| | |
| --- | --- |
| UI login | https://vault.workstation.co.uk/login |
| API | https://vault.workstation.co.uk |
| Docs | https://www.wslvault.org/ |
| KV mount | `kv` (versioned / Vault-compatible KV v2 API) |

Scoped API keys / tokens are created in the WSLVault UI. WSLVault does not
implement HashiCorp `auth/token/create` or `sys/policies`.

## Path layout

| K8s Secret | WSLVault path (under mount `kv`) | Expected env keys |
| --- | --- | --- |
| `jobshout-core` | `jobshout/<ring>/core` | `DATABASE_PASSWORD`, `JWT_SECRET`, `PYTHON_SIDECAR_SECRET`, `SECRETS_ENCRYPTION_KEY` (see below) |
| `jobshout-cms` | `jobshout/<ring>/cms` | `OPSAPI_API_KEY` (no gateway/Gemini keys). On **int** also `OPSAPI_API_KEY_PREVIOUS`, `OPSAPI_TOKEN` and the image store's `MINIO_ENDPOINT`, `MINIO_ACCESS_KEY`, `MINIO_SECRET_KEY`, `MINIO_USE_SSL` — leave them out and int stops saving generated images |
| `jobshout-research` | `jobshout/<ring>/research` | `BRAVE_SEARCH_API_KEY`, optional research `GITHUB_TOKEN` |
| `jobshout-review` | `jobshout/<ring>/review` | `GITHUB_TOKEN`, `REVIEW_BOT_TOKEN` |
| `jobshout-mail` | `jobshout/<ring>/mail` | `GMAIL_CLIENT_ID`, `GMAIL_CLIENT_SECRET`, `GMAIL_TOKEN_KEY` |
| `jobshout-google` | `jobshout/<ring>/google` | `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET` |
| `jobshout-linkedin` | `jobshout/<ring>/linkedin` | `LINKEDIN_CLIENT_ID`, `LINKEDIN_CLIENT_SECRET`, `LINKEDIN_TOKEN_KEY` |
| `jobshout-meta` | `jobshout/<ring>/meta` | `META_APP_ID`, `META_APP_SECRET`, `META_WEBHOOK_VERIFY_TOKEN`, `META_TOKEN_KEY`; optional `META_GRAPH_VERSION` |
| `jobshout-seo` | `jobshout/<ring>/seo` | `SEO_TOKEN_KEY` (seal named GitHub PATs for SEO Analyst; falls back to `META_TOKEN_KEY` / `GMAIL_TOKEN_KEY` if unset) |
| `jobshout-wslproxy` | `jobshout/<ring>/wslproxy` | `WSLPROXY_API_TOKEN` and/or `WSLPROXY_USERNAME`+`WSLPROXY_PASSWORD`; optional `WSLPROXY_MCP_API_KEY` |
| `jobshout-secretsrot` | `jobshout/<ring>/secretsrot` | `SECRETS_VAULT_ADDR`, `SECRETS_VAULT_TOKEN`, `RP_API_TOKEN`; optional `SECRETS_ROT_GITHUB_TOKEN` |
| `jobshout-llm` | `jobshout/<ring>/llm` | Any of `OPENAI_API_KEY`, `CLAUDE_API_KEY` (or `ANTHROPIC_API_KEY`), `GEMINI_API_KEY`. Each key set adds that provider to the model picker (the Gemini and OpenAI keys also enable their image models — keep every model key here, not in hand-made Secrets); which models it offers is `ai.*Model` / `ai.*Models` in the chart values, not a secret. On **prod** `CLAUDE_API_KEY` is an **AWS Bedrock** API key: `values-prod.yaml` points Claude at Bedrock London (`ai.claudeBaseURL`); other rings use Anthropic directly |
| `jobshout-gateways` | `jobshout/<ring>/gateways` | `OLLAMA_JWT_SECRET`, `IMAGE_JWT_SECRET` |
| `jobshout-strix` | `jobshout/<ring>/strix` | `STRIX_JWT_SECRET` (separate from gateways on purpose) |
| `jobshout-push` | `jobshout/<ring>/push` | `FCM_SERVICE_ACCOUNT_JSON`: the whole Firebase service account key file (JSON, one value), for Android push. Unset leaves push off. Int only so far; see `docs/plans/09-android-app.md` |
| `jobshout-receptionist` | `jobshout/<ring>/receptionist` | `RECEPTIONIST_VOICE_SECRET` (32+ characters), `RECEPTIONIST_VOICE_PASSWORD`; both shared with voice-service. Int only so far; see `voice-service/README.md` |
| `jobshout-marketing` | `jobshout/<ring>/marketing` | `OPSAPI_MARKETING_API_KEY` (marketing-profile key, never the CMS key), `OPSAPI_MARKETING_NAMESPACE`, `OPSAPI_MARKETING_ORG_IDS`, `MARKETING_TEST_RECIPIENTS`. Int only so far; see `docs/marketing-manager.md` |

`<ring>` is `int`, `test`, `acc`, or `prod`. Keys must match env names exactly
(`GEMINI_API_KEY`, not `geminiApiKey`).

`jobshout-secretsrot-kube` (kubeconfig file mount) stays out-of-band for now.

## Populate a path (before first ESO sync)

Seed from the live k8s Secret when migrating. Keep values in your terminal or
the UI only — never paste them into git, tickets, chat, or PR bodies.

### UI

1. Sign in at https://vault.workstation.co.uk/login.
2. Open the `kv` engine and create (or edit) the path, e.g. `jobshout/int/llm`.
3. Add each env key with its value (exact names from the table above).
4. A save replaces every key at the path: re-enter the keys already there
   (e.g. `CLAUDE_API_KEY` on `jobshout/prod/llm`) along with the new one.

Read a value locally to paste into the UI:

```bash
kubectl -n int get secret jobshout-llm -o jsonpath='{.data.GEMINI_API_KEY}' | base64 -d
# paste into WSLVault UI; do not echo into shared logs
```

### `wslvault` CLI

Install (macOS / Linux, needs Rust):

```bash
cargo install --git https://github.com/bwalia/wslvault --locked wslvault-cli
# binary: ~/.cargo/bin/wslvault
```

Configure once (token/API key from the WSLVault UI — not HashiCorp `vault login`):

```bash
wslvault init
# endpoint: https://vault.workstation.co.uk
# writes ~/.wslvault/config.toml
#
# or non-interactive:
#   export WSLVAULT_ADDR=https://vault.workstation.co.uk
#   export WSLVAULT_TOKEN=…   # from vault-ui
#   export WSLVAULT_TENANT_ID=…
```

Seed a path (real subcommand is `secret`, not HashiCorp-style `kv`):

```bash
GEMINI_API_KEY=$(kubectl -n int get secret jobshout-llm -o jsonpath='{.data.GEMINI_API_KEY}' | base64 -d)
wslvault secret put jobshout/int/llm --data GEMINI_API_KEY="$GEMINI_API_KEY"
unset GEMINI_API_KEY

# confirm (avoid sharing full output)
wslvault secret get jobshout/int/llm --format json | jq 'keys'
```

Optional / missing secrets (`research`, `linkedin`, `meta`) can wait; refs are
`optional: true`. Populate **gemini / gateways / strix / cms / core** before
merge so ExternalSecrets can sync on deploy.

## `SECRETS_ENCRYPTION_KEY` (tenant secrets at rest)

The API seals tenant secrets with AES-256-GCM using `SECRETS_ENCRYPTION_KEY`
from `jobshout/<ring>/core`. These are org LLM provider keys, webhook signing
secrets, integration credentials (e.g. the OpsAPI key the Article Writer
saves for a website namespace) and MCP server credentials (`auth_header`, and
an address with more than a host in it). Without it the API logs
`SECRETS_ENCRYPTION_KEY not set` at boot and **refuses new integration and MCP
credentials**. In the UI that shows as "This server can't store keys encrypted
yet" in the Article Writer's website field.

- Generate once per ring: `openssl rand -hex 32` (64 hex chars are used as the
  raw key; any other value is hashed).
- **Never rotate or lose it.** A different or missing key makes every secret
  sealed with it unreadable, and users must re-enter them. Keep the Vault entry
  as the only copy of record and don't share a key across rings.
- Setting it on a ring that ran without one is safe: plaintext rows still read
  and are sealed the next time they are saved. MCP credentials are all sealed at
  the next boot. A release from before MCP encryption can't use sealed MCP
  credentials, so those connections fail after a rollback until you roll forward.
- After adding it, sync `jobshout-core` and restart `jobshout-api` (below).
  Verify with `SECRETS_ENCRYPTION_KEY` in the step 4 loop.

## After chart deploy: sync and restart

1. Wait for ESO (or force-sync):
   ```bash
   kubectl -n <ring> annotate externalsecret <name> force-sync="$(date +%s)" --overwrite
   kubectl -n <ring> get externalsecret <name>
   # STATUS=SecretSynced, READY=True
   ```
2. Confirm ESO owns the Secret (`ownerReferences` → ExternalSecret). Only then
   remove stale `kubectl.kubernetes.io/last-applied-configuration` annotations
   from hand-applied secrets. Chart `deletionPolicy: Retain` — removing a
   `vaultSecrets` entry does not delete the Secret.
3. Restart the API so it reloads env (prefer Ring Promoter with an explicit
   deployments list — never restart by `app.kubernetes.io/instance=jobshout`
   alone):
   ```bash
   # POST /api/apps/jobshout/rings/<ring>/restart
   # body: {"deployments":["jobshout-api"]}
   ```
4. Verify key presence only, not values:
   ```bash
   kubectl -n <ring> exec deploy/jobshout-api -- sh -c \
     'for k in GEMINI_API_KEY OPSAPI_API_KEY IMAGE_JWT_SECRET SECRETS_ENCRYPTION_KEY; do
        eval v=\$$k; echo "$k=$([ -n \"$v\" ] && echo SET || echo unset)"; done'
   ```

## Boundaries

- Keep `externalSecret.enabled=false` for Helm `jobshout-secrets` on k3s1.
- Do not put credentials in agent launch-form schema fields.
- `jobshout-strix` stays separate from `jobshout-gateways`.
- `jobshout-cms` holds CMS keys only so overlays do not surprise other rings.
