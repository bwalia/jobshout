# Agents, their AI steps and models

Every builtin agent declares its AI steps in its own package (`cost_steps.go`,
registered as `agentmodule.Module.Steps`). The agent page's **Models and cost**
panel, `POST /api/v1/agents/{id}/estimate` and the run receipt all read them.
Models are never named in code: each step says *where* its model comes from,
and the server resolves that from configuration at request time.

| Source | Resolved from |
|---|---|
| `agent` (text) | agent record's provider/model (when the step lets the agent choose, or a custom agent) → `AGENT_PROVIDER__/AGENT_MODEL__<BUILTIN>` → the step's env (`MAIL_MODEL`, …) → `LLM_PROVIDER`'s default model |
| `image` | org image route for the step's source → `IMAGE_PROVIDER` default (`imagegen.Router.Planned`) |
| `video` / `keyframes` / `speech` | workstation capabilities (`motion_model`, `keyframe_model`, `tts_model`), cached 5 min |
| `external` | a service of its own (Strix, review bot, AIVC): shown, not priced |

Prices come from `model_pricing` (seeded from `server/internal/usage/prices.go`),
the same book the Usage tab uses.

## Inventory

| Agent | Steps (model source) | Typical run | Notes |
|---|---|---|---|
| **Video Producer** | Script (text, `AGENT_MODEL__VIDEO_PRODUCER` / `VIDEO_MODEL`) · Voice (Kokoro, `VIDEO_TTS_MODEL`) · Pictures (`VIDEO_KEYFRAME_MODEL`, z-image-turbo) · Video (LTX-2, `VIDEO_LTX_MODEL`, only when animated) | 1 script call ≤ 8k tokens; shots = length/6 (3–30) | Workstation steps are self-hosted (free); recorded as one `video_render` row in seconds |
| **Course Generator** | Research · Outline · Write/review/revise/quiz per chapter · Images (cover + per chapter, `COURSE_IMAGES`) | scales with `chapters` (default 5, max 12) | agent's own model honoured |
| **Article Writer** | Research → Plan → Draft → Review → Revise · Cover image (`BLOG_COVER_IMAGES`) | ~25–30 min per article | agent's own model honoured |
| **JobShout.com writer** | Article Writer's steps + topic discovery when no topic given | | reuses `blog.CostSteps` |
| **Research** | ~10 research calls | | env model |
| **Mail** | Classify per thread (provider default) · Draft (`MAIL_MODEL`) | up to 25 messages per sync | |
| **Career** | Evaluate · CV (only `tailor_cv`) · Cover letter (good fit only) | | `CAREER_MODEL` |
| **LinkedIn** | 1 call per variant (`linkedin_*`) | | `LINKEDIN_MODEL` |
| **Facebook** | Calendar (`FACEBOOK_MODEL`) · Images (days × per_week / 7, when images=yes) | | |
| **Meta Lead Analyst** | Qualify per lead (`limit`, default 25, max 200) · Roll-up | | `META_LEAD_MODEL` |
| **Marketing Email** | 1–4 drafts · Hero image (`BLOG_COVER_IMAGES`) | | |
| **Linux Patch** | Plan (only `use_llm`) | 1 call | |
| **Images** | 1 picture | | org route `task_manager` or `IMAGE_PROVIDER` |
| **Pentester / PR Reviewer / Credit Controller** | external service | | not recorded, so not priced |
| **Custom agents** | Thinking (agent's model or Auto) | ~6 calls, ReAct up to 15 | LangChain/LangGraph sidecar calls not recorded |
| WAF Lab, AB Testing, SEO, Secrets Rotation, Company Web, Simpro, Marketing Manager, 8 marketplace helpers | none | | "No AI models" |

## Seeded prices (USD; GBP at `USD_GBP_RATE`)

| Model | Input / output per 1M tokens, or per unit |
|---|---|
| Claude Sonnet 5.5 | $2.00 / $10.00 |
| Claude Opus 5.5 | $4.00 / $20.00 |
| Claude Haiku 5.5 | $0.10 / $0.50 |
| GPT-5.5 | $5.00 / $30.00 |
| GPT-5.4 mini | $0.75 / $4.50 |
| GPT-5.4 nano | $0.20 / $1.25 |
| Gemini 3 Flash (preview) | $0.50 / $3.00 |
| Grok 4.7 | $2.00 / $6.00 |
| Mistral Small | $0.15 / $0.60 |
| FLUX.2 Pro | $0.03 per picture |
| GPT Image 1 | $0.042 per picture |
| Ollama, mflux, workstation (Kokoro, Z-Image, LTX-2) | self-hosted: free |
| Midjourney | not priced: "Price not available yet" |

## Estimate

Per step: typical measure × scale (the step's `ScaleBy` input, default/max)
priced by the book; blended with the viewer's last 20 successful runs (else the
org's) as `(history·n + price·2) / (n + 2)`. Range: price ×0.6–1.6 with no
history, else the spread of past runs widened to ×0.7–1.5. Credits only when
`USAGE_CREDIT_GBP` is set; a run above `AGENT_COST_CONFIRM_GBP` (default £1)
asks before it starts. Viewers for whom `USAGE_SHOW_PROVIDER_COST` hides money
see credits (or nothing); admins always see cost.
