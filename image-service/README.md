# JobShout Image Service

An HTTP front end for [mflux](https://github.com/filipstrand/mflux), so the
JobShout platform can generate images from a text prompt.

## Why this runs outside the cluster

mflux generates on Apple's [MLX](https://github.com/ml-explore/mlx) framework,
which needs a Metal GPU — it runs on Apple Silicon and nowhere else. The k3s1
nodes JobShout deploys to are amd64 Linux, so unlike every other component in
this repository, this one **cannot be containerised and scheduled onto the
cluster**. It runs natively on the workstation Mac.

That is the same shape the platform already uses for language models: Ollama
also runs on the workstation, and every ring points at
`https://ollama.workstation.co.uk` rather than at an in-cluster pod. This
service is deliberately built to sit behind that identical arrangement, so
`int`, `test`, `acc` and `prod` all reach one image generator the same way they
already reach one Ollama.

## Endpoints

| Method | Path           | Auth | Purpose                                        |
| ------ | -------------- | ---- | ---------------------------------------------- |
| `GET`  | `/health`      | no   | Liveness. Never loads a model.                 |
| `GET`  | `/api/models`  | yes  | Which image models exist, and which are local. |
| `POST` | `/api/generate`| yes  | Generate an image from a prompt.               |
| `POST` | `/api/videos`  | yes  | Queue a narrated video render. See [Video](#video). |
| `GET`  | `/api/videos[/{id}[/file]]` | yes | List renders, read one, download its MP4. |
| `GET`  | `/api/videos/capabilities` | yes | Which video stages are installed. |
| `DELETE` | `/api/videos/{id}` | yes | Cancel a render: queued at once, running at its next step. |

`/health` is deliberately unauthenticated and deliberately does not touch the
model: a health check that can fail for two different reasons cannot be used to
diagnose either of them.

### `POST /api/generate`

```json
{
  "prompt": "a clean editorial illustration of a lighthouse, warm amber tones",
  "model": "z-image-turbo",
  "width": 1024,
  "height": 576,
  "steps": 8,
  "seed": 42,
  "guidance": null,
  "negative_prompt": ""
}
```

Responds with the PNG base64-encoded in JSON rather than as image/png bytes:

```json
{ "image_base64": "iVBOR…", "model": "z-image-turbo", "seed": 42,
  "width": 1024, "height": 576, "steps": 8, "duration_ms": 14832 }
```

JSON because the caller stores the result in object storage and records
metadata alongside it — the seed especially, since a seed is the only way to
reproduce a given image later, and a raw image body has nowhere to put one.

## Authentication

Requests are authenticated exactly as the Ollama gateway authenticates them:
an HS256 JWT in the **`x-api-key`** header (no `Bearer` prefix), carrying an
`app` claim, signed with a shared secret. `server/internal/llm/ollama_auth.go`
mints these on the Go side and `internal/imagegen` reuses that minting.

Set the secret with `IMAGE_JWT_SECRET`. **When it is unset the service accepts
every request**, which is what makes a local development run work without
ceremony — the same nil-auth-is-valid rule the Go client follows. Never leave it
unset on a host that is reachable from outside the machine.

## Running it

```bash
cd image-service
./run.sh                       # foreground, port 11435
IMAGE_JWT_SECRET=… ./run.sh    # authenticated
```

`run.sh` uses the `mflux` tool environment installed by `uv` — mflux and its MLX
dependencies are multi-gigabyte, and installing a second copy into a private
virtualenv wastes disk to no purpose. It adds only FastAPI and uvicorn, which
that environment does not already carry.

To keep it running across logins, install the launchd agent:

```bash
./install-launchd.sh           # loads com.jobshout.image-service
launchctl list | grep jobshout
```

An agent only loads when you log into the desktop. A workstation reached over
SSH should run it as a **daemon** instead, which starts at boot with nobody
logged in (still as your user, with the same environment and logs). It takes
its settings from the agent plist and then disables the agent:

```bash
sudo ./install-launchdaemon.sh
sudo launchctl print system/com.jobshout.image-service | head -20
```

## Models

`GET /api/models` reports every model this service will run, each marked with
whether its weights are already in the local Hugging Face cache. Only cached
models generate promptly; the rest download tens of gigabytes on first use,
which is why the distinction is reported rather than hidden. Each entry also
carries `default_steps` — what that model gets when a request names no count.

Two models have weights on this machine:

| Name              | Repo                                | Steps | 1024×576 |
| ----------------- | ----------------------------------- | ----- | -------- |
| `z-image-turbo`   | `Tongyi-MAI/Z-Image-Turbo`          | 8     | ~40 s    |
| `qwen-image-2512` | `mlx-community/Qwen-Image-2512-4bit`| 20    | ~3.5 min |

`z-image-turbo` is the service's own default — the one a bare request with no
model gets — because a caller that did not choose is better served waiting
seconds than minutes. The platform names its model explicitly, so what an
article cover uses is set by `ai.imageModel` in the Helm values, not here.

### Third-party models

`qwen-image-2512` is not one of mflux's built-in entries. It is a community
4-bit MLX build of Qwen-Image-2512, reached on the command line as
`--model mlx-community/Qwen-Image-2512-4bit --base-model qwen`; `_CUSTOM_MODELS`
in `app/models.py` is that same pair given a name. Adding another third-party
repo means adding a row there and nothing else.

It is deliberately **not** called `qwen-image`. mflux already uses that name for
`Qwen/Qwen-Image` — a different, unquantised, roughly 60 GB repo that is not on
this disk. Collapsing the two into one name would mean a request either
generating in minutes or downloading for an hour, with nothing in the request to
say which.

Because the published repo is already 4-bit, `IMAGE_QUANTIZE` is ignored for it:
quantising an already-quantised tensor does not make it smaller, only worse.

### Disabling a model on one host

The catalogue answers what mflux can run and what is on this disk. It does not
answer what *this machine* can afford to run: a model whose weights are cached
still has to fit in the GPU beside everything else the workstation is doing, and
the largest entries evict the small turbo model that nearly every request
actually wants.

`IMAGE_DISABLED_MODELS` names catalogue entries this host refuses:

```bash
IMAGE_DISABLED_MODELS=qwen-image,qwen-image-2512 ./run.sh
```

Filtering happens in `catalogue()`, which `is_known()` reads — so a disabled
model is missing from `GET /api/models` **and** rejected by `POST /api/generate`,
rather than merely hidden from the picker while still loadable by anyone who
names it directly.

The code that loads these models is untouched, so the capability stays for a host
with room for it. Matching is on the exact catalogue name, so a family with more
than one entry needs each listed: `qwen-image` (mflux's unquantised ~60 GB
Qwen/Qwen-Image) and `qwen-image-2512` (the 4-bit repo in `models.py`) are two
different downloads, and disabling either alone leaves the other reachable.

`install-launchd.sh` writes both into the plist by default, because the
workstation agent runs with `IMAGE_MAX_LOADED_MODELS=1` and a Qwen load there
costs the next cover request a cold start.

## Concurrency and memory

Generation is **serialised behind a single lock**. A 27B-parameter image model
peaks around 27 GB of MLX memory for one 512×512 image; two at once do not fit,
and the failure mode is not a slow response but an out-of-memory kill that takes
the whole service with it. Requests queue instead, and `IMAGE_QUEUE_TIMEOUT`
bounds how long a caller waits for the lock before being told the service is
busy.

MLX GPU streams are **thread-local**. Load and generate therefore run on one
dedicated worker thread for the process lifetime. Dispatching each request onto
`asyncio.to_thread`'s default multi-worker pool (without that pin) reuses a
cached model from the wrong thread and fails with
`There is no Stream(gpu, N) in current thread`.

Loaded models are cached in memory, keyed by name. `IMAGE_MAX_LOADED_MODELS`
(default 1) bounds that cache — raising it lets a second model stay resident and
is a good way to run the machine out of memory.

## Configuration

| Variable                  | Default         | Meaning                                     |
| ------------------------- | --------------- | ------------------------------------------- |
| `IMAGE_HOST`              | `0.0.0.0`       | Bind address.                                |
| `IMAGE_PORT`              | `11435`         | Bind port (11434 is Ollama's).               |
| `IMAGE_JWT_SECRET`        | *(unset)*       | Shared secret. Unset means no auth.          |
| `IMAGE_DEFAULT_MODEL`     | `z-image-turbo` | Model used when a request names none.        |
| `IMAGE_DEFAULT_STEPS`     | *(unset)*       | Steps when a request names none. Unset means the model's own — 8 for turbo, 20 otherwise. Setting it overrides every model at once. |
| `IMAGE_MAX_STEPS`         | `50`            | Ceiling; a huge step count is a denial of service against a single-GPU host. |
| `IMAGE_MAX_DIMENSION`     | `1536`          | Ceiling on width and height.                 |
| `IMAGE_QUEUE_TIMEOUT`     | `600`           | Seconds a queued request waits for the lock. |
| `IMAGE_DISABLED_MODELS`   | *(unset)*       | Comma-separated catalogue names this host refuses to run. |
| `IMAGE_MAX_LOADED_MODELS` | `1`             | How many models stay resident.               |
| `IMAGE_QUANTIZE`          | *(unset)*       | 3/4/5/6/8 — quantise on load to cut memory.  |
| `IMAGE_LOG_LEVEL`         | `info`          | Log level.                                   |

## Video

The same process renders narrated videos for the Video Producer agent: a list of
shots (narration + picture description) in, one MP4 out. It lives here rather
than in a second service because it needs the same GPU, the same lock and the
same gateway host — a separate service would need its own edge vhost, router
port-forward and secret, and would race this one for memory.

```
narration (Kokoro, mlx-audio) → keyframe per shot (this service's image model)
  → motion per shot (LTX-2, ltx-2-mlx; optional) → ffmpeg: captions, fades, concat
```

The narration's length sets each shot's length. A shot whose animation fails —
or a job that asks for none — gets a slow Ken Burns move over its still, so
motion can only improve a video, never fail it. Details are in `app/video.py`
and [docs/video-generation.md](../docs/video-generation.md).

**Install the tools once** (ffmpeg-full, a TTS virtualenv, an LTX virtualenv and
their weights, ~40 GB):

```bash
./install-video-tools.sh
```

Tools are found at `~/.jobshout/media-tools/…` by default and checked per
request, so installing them needs no restart. Renders run with
`HF_HUB_OFFLINE=1`: a missing weight fails in a second rather than starting a
30 GB download mid-render.

**API.** `POST /api/videos` returns 202 with the job; poll `GET /api/videos/{id}`
until `status` is `done` or `failed`, then fetch `GET /api/videos/{id}/file`.
The caller chooses `id`, so a retried submission finds the job it already
started. `ref` is opaque metadata handed back on every read — the platform puts
the board task there so a restarted server can find its renders.

```json
{ "id": "…uuid…", "title": "The Last Keeper", "format": "landscape",
  "voice": "bm_george", "style": "cinematic, golden-hour light",
  "motion": true, "captions": true,
  "shots": [{ "narration": "For two hundred years…", "visual": "A white stone lighthouse…" }],
  "ref": { "task_id": "…", "org_id": "…" } }
```

**Jobs** run one at a time behind the image GPU lock, which is taken per clip,
so a cover image waits minutes, not an hour. Job state is written next to the
files under `VIDEO_DIR`; a restart re-queues interrupted jobs (twice at most)
and keeps finished ones for `VIDEO_KEEP_DAYS`.

| Variable | Default | Meaning |
| --- | --- | --- |
| `VIDEO_LTX_MODEL` | `dgrauet/ltx-2.3-mlx-q8` | Motion model. `dgrauet/ltx-2.5-mlx-q8` is better but gated: accept its licence on Hugging Face, `hf auth login` on this host, re-run the installer with the same variable, then set it in the plist. |
| `VIDEO_LTX_ARGS` | `--distilled` | Extra ltx-2-mlx flags (pipeline choice). |
| `VIDEO_MAX_CLIP_FRAMES` | `121` | Longest animated clip (8n+1 frames at 24 fps ≈ 5 s); narration beyond it holds the last frame. |
| `VIDEO_KEYFRAME_MODEL` | `IMAGE_DEFAULT_MODEL` | Image model for each shot's still. |
| `VIDEO_TTS_MODEL` / `VIDEO_DEFAULT_VOICE` | Kokoro-82M / `af_heart` | Narration. |
| `VIDEO_DIR` | `~/.jobshout/videos` | Job state and files. |
| `VIDEO_TOOLS_DIR` | `~/.jobshout/media-tools` | Where the installer puts the tools. |
| `VIDEO_MAX_SHOTS` / `VIDEO_MAX_QUEUE` | `30` / `4` | Per-video and queue ceilings. |
| `VIDEO_KEEP_DAYS` | `7` | How long finished renders stay on disk. |
| `VIDEO_OMNI_CONCURRENCY` | `3` | Gemini Omni Flash clips requested at once (hosted; no GPU). |
| `VIDEO_OMNI_TIMEOUT` | `600` | Seconds one Omni clip may take. |
| `VIDEO_OMNI_BASE_URL` | `https://generativelanguage.googleapis.com` | Gemini API host. The model and key come with each job from the platform; the key is kept in memory only. |
