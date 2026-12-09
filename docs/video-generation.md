# Video generation (Video Producer)

The **Video Producer** agent turns a topic into a narrated video. You give it a
topic, a length and a format. It writes the script, then the workstation draws,
animates, voices, captions and edits it into an MP4 that lands on the board task.

By default every model is open-weight and runs locally: nothing leaves the
network, and a video costs workstation time, not money. One launch option
changes that: **Animated with Gemini Omni Flash** sends each shot's still and
description to Google to animate (paid, about $0.07 per second; see
[Gemini Omni Flash](#gemini-omni-flash-hosted-motion)).

## How a run works

```
 int/test/acc/prod (Go)                       workstation (image-service, Mac Studio)
 ─────────────────────                        ───────────────────────────────────────
 1. script: platform LLM → title + shots ─┐
    (narration + a picture per shot)      │   POST /api/videos  (JWT gateway,
                                          └──> images.workstation.co.uk)
                                                2. narration   Kokoro-82M  (mlx-audio)
                                                3. keyframes   z-image-turbo (mflux)
                                                4. motion      LTX-2.3 distilled (ltx-2-mlx)
 6. poll ◄──── GET /api/videos/{id} ───────     5. assembly    ffmpeg: captions, fades, concat
 7. fetch MP4 → MinIO → link on the board task
```

- **The narration sets the timing.** Each shot lasts as long as its line of
  narration, plus a short pause. Pictures follow the voice; the voice is never
  squeezed to fit the pictures.
- **Characters stay consistent** because the script describes a recurring
  person or place with the same details every time it appears. The script
  prompt requires this.
- **Motion can only help.** If a shot's animation fails, or LTX is not
  installed, that shot uses a slow camera move over its still. The run carries
  on, and the board says which shots fell back.

The pipeline lives in `image-service/app/video.py`, and the agent in
`server/internal/video/`.

## Why it renders inside the image service

Video needs the same GPU as images, and that GPU is not in the cluster (MLX is
Apple Silicon only — see [image-generation.md](image-generation.md)). Putting
video in the same process means:

- **One GPU lock.** It is taken per clip, so a cover image waits for the current
  clip (minutes), not the whole video (an hour), and the two never load models
  side by side and run out of memory.
- **No new infrastructure.** Rings reach video over the existing
  `images.workstation.co.uk` gateway with the existing `IMAGE_JWT_SECRET`.
  A second service would need its own edge vhost, router port-forward and
  secret, all kept in sync by hand.

## Using it

Open **Task Manager → Video Producer** (or ask in chat: "make a 60-second video
about …").

| Field | Notes |
| --- | --- |
| Kind | **Explainer / documentary** (realistic scenes, the original behaviour), **Anime** (an animated story, anime-style script and look), or **Product promo** (benefit-led ad script; its hero shots use the uploaded product photo). |
| Topic | Required. One sentence is enough. For a product video, what the product is / what to cover. |
| Length | 30 s – 3 min. About 2.5 words of narration per second, one shot per ~6 s. |
| Format | Landscape 16:9, or portrait 9:16 for Shorts, Reels and TikTok. |
| Pictures | **Animated** (LTX, ~12 min of GPU per shot), **Animated with Gemini Omni Flash** (hosted, about 2 min per shot, paid), or **stills** with camera moves (~1.5 min per shot). |
| Voice | Kokoro voices in US English, UK English and Hindi. The voice also picks the script's language. |
| Style | Appended to every shot, so the whole video looks the same. Left blank, each kind picks a fitting look (anime → cel-shaded; product → clean studio photography). |
| Product name | Product videos only. Named in the ad copy. |
| Product photo | Product videos only. Uploaded (PNG/JPEG/WebP/GIF, ≤5 MB). The script marks which shots are the product; those shots use the real photo (fitted onto the frame, never LTX-animated so it is not warped), the rest are drawn as supporting/lifestyle shots. Left empty, the product is drawn from the description. |
| Captions | Burned in, timed to the narration. |

**How the kinds differ.** Only the *script prompt* and the *default style*
change per kind — the render pipeline is the same. A product video additionally
carries the photo: the web uploads it to `POST /api/v1/images/upload` (stored in
the image bucket, org-scoped), and the server reads it back and sends the bytes
to the workstation inline (its stored-image URLs do not resolve from the
workstation gateway). A shot marked `shows_product` uses that photo as its
keyframe; everything else is unchanged.

**Watch it work:** Agents → **Video Producer** → **Workspace**. Every video is
listed, and the selected one shows what the agent is doing right now — writing
the script, waiting for the workstation, recording narration, drawing each
shot, animating each shot ("Animating shot 4 of 10"), editing, saving — with a
progress bar, time spent and time left, the script, a Cancel button, and the
finished video with a download link. It refreshes every few seconds while
anything is running. A task's "Open the agent" link lands on that task's video.

The task first gets the script and an estimate. When the video is ready, it gets
a link and moves to **done**. A one-minute video (10 shots) takes about
**15 minutes as stills** and about **2 hours animated**. Animation is the slow
part, so stills are the right choice for drafts.

## Gemini Omni Flash (hosted motion)

Picking **Animated with Gemini Omni Flash** changes only step 4. Narration,
keyframes, captions and assembly stay on the workstation. For each shot, the
workstation sends its keyframe (as the first frame) and its picture description
to Gemini Omni Flash (`POST /v1beta/interactions` on the Gemini API, task
`image_to_video`, 720p, the shot's length rounded up to whole seconds, 3–15 s).
Three shots are in flight at once, and the GPU lock is not taken. Omni's own
soundtrack is dropped for the narration.

- **Why Omni and not Veo.** Google shut Veo 3.1 down on the Gemini API on
  2026-10-22 and named Omni Flash as its successor there. Veo 3.1 still exists on
  Google Cloud, but only in `us-central1` and without pay-as-you-go.
- **Cost.** $0.07 per second of 720p output ($12/1M output tokens), billed on
  the seconds requested. A one-minute video is about 66 billed seconds, or
  ~$4.60. The agent's cost panel estimates it before launch (`video_render_omni`
  step). The run records it in Usage as provider `gemini` with the seconds
  billed.
- **The key.** This uses the platform's own `GEMINI_API_KEY` (Vault
  `jobshout/<ring>/llm`). The API sends it with the render. The workstation keeps
  it in memory for that job only: it is never written to `job.json`, never
  returned by the API and never logged. Interactions are made with
  `store=false`, so Google does not keep them for later turns.
- **What leaves the network.** Each shot's still and picture description go to
  Google. The narration text, voice and product name do not. Product hero shots
  that use the uploaded photo are not sent (they keep their camera move, as
  with LTX).
- **It still only degrades.** A shot Omni refuses (safety filter) or fails on
  keeps its still, and the board says so. 429 and 5xx errors are retried once.
  If the server has no `VIDEO_OMNI_MODEL` or `GEMINI_API_KEY`, or the
  workstation runs an older image-service, the launch animates with LTX (or
  stills) and the task says why. A job requeued by a workstation restart has
  lost its in-memory key and finishes with LTX.
- **Turn it off** with `ai.videoOmniModel: ""` in the ring's values. Launches
  that pick it then use LTX.

## Measured on the workstation (M4 Max, 128 GB)

| Stage | Time | Peak memory |
| --- | --- | --- |
| Script (platform LLM) | 1–3 min | (Ollama) |
| Narration, per shot (Kokoro, warm) | ~6 s | < 1 GB |
| Keyframe, 1024×576, 8 steps (z-image-turbo) | ~80 s | ~29 GB |
| Animated clip, 5 s (121 frames) at 1024×576, LTX-2.3 distilled two-stage | ~9.8 min | ~38 GB |
| Animated clip, 1 s (25 frames), same settings | ~2.7 min | — |
| Stills video, 3 shots end to end | 4 min 40 s | — |

An animated clip costs about 25 s of fixed overhead (model load, text encoding).
The rest is two denoising passes: about 8 s per step at half resolution, then
about 23 s per step for the full-resolution refine. Both scale with clip length.
LTX-2.5 ranks higher for motion quality, but its speed on this Mac is not yet
measured. Switching to it is described below.

## Operating it

**Install or repair the tools on the workstation** (idempotent):

```bash
cd image-service && ./install-video-tools.sh
```

This installs ffmpeg-full, a narration venv (mlx-audio 0.5.8 + Kokoro, with
every offered voice pre-fetched) and an LTX venv (ltx-2-mlx pinned to a tested
commit). It downloads only the weights the distilled pipeline loads (~30 GB for
LTX-2.3).

**If launches fail with a gateway 403/401** (or int logs `resume check
skipped — workstation unreachable`), follow
[image-gateway-secret-runbook.md](image-gateway-secret-runbook.md).

**Check what the workstation can do:** `GET /api/videos/capabilities`. When you
launch, the agent runs the same check and refuses up front if ffmpeg or
narration is missing, instead of failing an hour later.

**Upgrade to LTX-2.5** (better motion, gated weights):
1. Accept the licence at huggingface.co/dgrauet/ltx-2.5-mlx-q8 (free under $10M
   annual revenue).
2. On the workstation, run `~/.jobshout/media-tools/ltx-2-mlx/.venv/bin/hf auth login`.
3. Run `VIDEO_LTX_MODEL=dgrauet/ltx-2.5-mlx-q8 ./install-video-tools.sh`.
4. Add `VIDEO_LTX_MODEL=dgrauet/ltx-2.5-mlx-q8` to the image-service launchd
   plist's EnvironmentVariables and restart the service.

**Relaunching a task cancels its previous render.** Only the task's latest
run is ever collected, so an earlier one would otherwise hold the shared GPU for
hours and queue ahead of the video you are waiting for. A queued render is
dropped at once; a running one stops at its next step (its tool is killed).

**Restarts are safe on both sides.**
- **Workstation restart:** the service re-queues interrupted jobs (at most twice)
  and keeps finished ones for 7 days.
- **API restart:** 30 s after boot, the server lists the workstation's jobs,
  finds the ones whose board task is still in progress, and resumes following
  them. Every ring shares the workstation, so each ring only resumes tasks in
  its own database.

## How progress is recorded

Each launch is a `video_runs` row (migration 068), written at every step: the
Go service records the script and the waiting; while the workstation renders,
the service's 20-second progress check copies the workstation's own stage and
message into the row. The tab reads `GET /api/v1/videos/runs` (org-scoped) and
cancels with `POST /api/v1/videos/runs/{id}/cancel`.

A run cut off by a server restart while writing its script is failed at the
next boot (nothing else would finish it); one cut off while rendering is
followed again. Renders launched before runs were recorded are adopted into a
row when their task is still waiting for them.

## Configuration

Go server (all optional):

| Variable | Default | Meaning |
| --- | --- | --- |
| `VIDEO_MODEL` | provider default | LLM model that writes scripts (per-agent model settings also apply). |
| `VIDEO_MAX_RUNTIME` | `4h` | Minimum deadline for one run. A long video gets twice its expected render time plus 15 minutes, so a 3-minute animated video is not abandoned mid-render. |
| `VIDEO_POLL_INTERVAL` | `20s` | How often a render's progress is checked. |
| `VIDEO_OMNI_MODEL` | chart `ai.videoOmniModel` (`gemini-omni-1.2-flash`) | Gemini Omni Flash model for **Animated with Gemini Omni Flash**. Empty: those launches use LTX. Needs `GEMINI_API_KEY`. |

Workstation (image-service), all optional: `VIDEO_OMNI_CONCURRENCY` (3, shots
in flight), `VIDEO_OMNI_TIMEOUT` (600 s per clip), `VIDEO_OMNI_BASE_URL`.

The agent reuses `IMAGE_BASE_URL`, `IMAGE_JWT_SECRET`, MinIO and
`FRONTEND_BASE_URL`. If `IMAGE_BASE_URL` is unset, the agent reports itself as
not configured.

Workstation settings are listed in
[image-service/README.md](../image-service/README.md#video).

## Deliberately not done (yet)

- **Background music.** ACE-Step 1.5 (MIT) is the candidate. Narration-only
  videos are complete without it.
- **Lip-synced presenters.** No talking-head model that runs well on Apple
  Silicon passes licence review today.
- **Character reference images.** The FLUX.2 klein edit model in mflux could
  condition every shot on one character sheet. Today consistency comes from the
  script's wording, which holds well for one or two recurring subjects.
- **A dedicated tab.** The schema form, the board task and the stored MP4 cover
  it.
