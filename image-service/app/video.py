"""Narrated video rendering: a list of shots in, one MP4 out.

The platform writes the script. This module turns it into a film on the
workstation GPU, one stage at a time:

  narration  Kokoro TTS (mlx-audio), one clip per shot. Its length sets the
             shot's length, so pictures follow the voice rather than the voice
             being squeezed into pictures.
  keyframes  the image model this service already serves, one still per shot.
  motion     LTX-2 (ltx-2-mlx) animates each still, or Gemini Omni Flash does
             when the job asks for the hosted engine. Optional, and never fatal:
             a shot whose animation fails, or a job that asks for none, gets a
             slow camera move over the still instead. Motion can only make a
             video better; it cannot fail one.
  assembly   ffmpeg: captions burned in, a short fade at each cut, concat.

Jobs take minutes to an hour, so the API is submit-and-poll, and a job's state
lives on disk next to its files so a restart neither loses a finished video nor
forgets a queued one. One job renders at a time. The GPU lock in generator.py is
shared: a cover image requested mid-render waits for the current clip, not for
the whole video.

TTS and LTX run as subprocesses from their own virtualenvs. They pin MLX
versions that differ from mflux's, and a process that exits hands every byte
back to the OS — which a 30 GB video model must do before the next still is
drawn.
"""

from __future__ import annotations

import base64
import json
import logging
import math
import os
import queue
import re
import shutil
import subprocess
import threading
import time
import urllib.error
import urllib.request
import uuid
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from pathlib import Path

from app import config, models
from app.generator import GenerationBusy, generator

logger = logging.getLogger(__name__)

FPS = 24

# (model width, model height, output width, output height). Models render at a
# size they are quick at — keyframes need multiples of 16, LTX multiples of 32 —
# and ffmpeg scales to a frame size every player expects.
FORMATS = {
    "landscape": (1024, 576, 1280, 720),
    "portrait": (576, 1024, 720, 1280),
}

# A few Kokoro voices worth offering. The first letter is the language Kokoro
# speaks them in (a: US English, b: UK English, h: Hindi), so the voice alone
# picks the pronunciation.
VOICES = ["af_heart", "af_bella", "am_michael", "am_fenrir", "bf_emma", "bm_george", "hf_alpha", "hm_omega"]

QUEUED, RUNNING, DONE, FAILED, CANCELLED = "queued", "running", "done", "failed", "cancelled"

# Padding after each line of narration, so one sentence does not run straight
# into the next shot's first word.
SHOT_TAIL = 0.5
AUDIO_LEAD = 0.15
MIN_SHOT = 2.0
FADE = 0.25

_ID = re.compile(r"^[A-Za-z0-9-]{8,64}$")
_VOICE = re.compile(r"^[a-z]{2}_[a-z]+$")


class RenderError(Exception):
    """A stage failed in a way worth showing the caller as-is."""


class Cancelled(Exception):
    """The job was cancelled while it rendered. Not a RenderError: a cancelled
    clip must stop the video, not fall back to a still and carry on."""


class QueueFull(Exception):
    """Too many jobs already waiting for the GPU."""


def valid_id(job_id: str) -> bool:
    return bool(_ID.match(job_id))


def valid_voice(voice: str) -> bool:
    return bool(_VOICE.match(voice))


def clip_frames(seconds: float) -> int:
    """Frames for an LTX clip covering `seconds`: on LTX's 8n+1 grid, within bounds."""
    frames = 8 * round(seconds * FPS / 8) + 1
    return max(25, min(frames, config.VIDEO_MAX_CLIP_FRAMES))


def shot_seconds(narration_seconds: float) -> float:
    return max(MIN_SHOT, AUDIO_LEAD + narration_seconds + SHOT_TAIL)


# ─── Gemini Omni Flash (hosted motion) ───────────────────────────────────────
# One Interactions API call per shot: the shot's still as the first frame, its
# picture description as the prompt. Clips come back as 720p MP4 with Omni's
# own soundtrack, which assembly drops for the narration like any other clip.

OMNI_MIN_SECONDS, OMNI_MAX_SECONDS = 3, 15


def omni_seconds(shot_length: float) -> int:
    """Whole seconds to ask Omni for: the shot, within what the model accepts.

    Billed per second, so never more than the shot needs; a shot longer than
    the model's limit holds the clip's last frame (assembly does that).
    """
    return max(OMNI_MIN_SECONDS, min(OMNI_MAX_SECONDS, math.ceil(shot_length)))


def omni_prompt(visual: str) -> str:
    # The still is already the shot: ask for movement within it, not a new
    # film. Omni otherwise cuts between several shots and adds speech or text.
    return (f"Animate this picture as its first frame, in one continuous shot: {visual}. "
            "Natural, subtle motion; steady cinematic camera. "
            "No scene cuts. No on-screen text. No dialogue or narration.")


def omni_request(model: str, still_png_b64: str, prompt: str, portrait: bool, seconds: int) -> dict:
    """The interactions.create body for one shot."""
    return {
        "model": model,
        "input": [
            {"type": "image", "data": still_png_b64, "mime_type": "image/png"},
            {"type": "text", "text": prompt},
        ],
        "response_format": {
            "type": "video",
            "aspect_ratio": "9:16" if portrait else "16:9",
            "duration": f"{seconds}s",
            # The output frame is 1280x720 (or 720x1280); 720p is also the
            # price the platform's cost estimate uses.
            "resolution": "720p",
            "delivery": "inline",
        },
        "generation_config": {"video_config": {"task": "image_to_video"}},
        # Nothing to continue later, and nothing of the customer's kept on
        # Google's side longer than the call.
        "store": False,
        "background": False,
    }


def omni_video(response: dict) -> tuple[bytes | None, str]:
    """The clip in an interaction response: (inline bytes, or None and its uri)."""
    if response.get("status") not in (None, "completed"):
        raise RenderError(f"Omni ended {response.get('status')!r}")
    for step in response.get("steps") or []:
        if step.get("type") != "model_output":
            continue
        for part in step.get("content") or []:
            if part.get("type") != "video":
                continue
            if part.get("data"):
                return base64.b64decode(part["data"]), ""
            if part.get("uri"):
                return None, part["uri"]
    raise RenderError("Omni returned no video (the prompt or picture may have been blocked by its safety filter)")


def _omni_http(req: urllib.request.Request, timeout: float) -> bytes:
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.read()
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", "replace")
        detail = body
        try:
            detail = json.loads(body).get("error", {}).get("message") or body
        except (ValueError, AttributeError):
            pass
        raise RenderError(f"Omni returned {exc.code}: {' '.join(str(detail).split())[:300]}") from exc
    except (urllib.error.URLError, TimeoutError, OSError) as exc:
        raise RenderError(f"could not reach Omni: {exc}") from exc


def omni_generate(api_key: str, body: dict) -> bytes:
    """Make one clip with Omni and return its MP4 bytes."""
    headers = {"Content-Type": "application/json", "x-goog-api-key": api_key}
    req = urllib.request.Request(f"{config.VIDEO_OMNI_BASE_URL}/v1beta/interactions",
                                 data=json.dumps(body).encode(), headers=headers, method="POST")
    data, uri = omni_video(json.loads(_omni_http(req, config.VIDEO_OMNI_TIMEOUT)))
    if data is None:
        data = _omni_http(urllib.request.Request(uri, headers={"x-goog-api-key": api_key}),
                          config.VIDEO_OMNI_TIMEOUT)
    if not data:
        raise RenderError("Omni returned an empty video")
    return data


def caption_cues(text: str, start: float, duration: float, max_words: int = 7) -> list[tuple[float, float, str]]:
    """Split narration into short on-screen lines, timed across its audio.

    Kokoro returns no word timestamps. For steady narration, character count
    tracks speaking time closely enough that a line is never more than a word
    or two out, which reads as in sync.
    """
    words = text.split()
    if not words or duration <= 0:
        return []
    chunks: list[str] = []
    current: list[str] = []
    for word in words:
        current.append(word)
        # Break at the size limit, or early at punctuation once the line is
        # long enough not to flash past.
        if len(current) >= max_words or (word[-1] in ".,;:!?" and len(current) >= 3):
            chunks.append(" ".join(current))
            current = []
    if current:
        chunks.append(" ".join(current))

    total = sum(len(c) for c in chunks)
    cues = []
    t = start
    for chunk in chunks:
        d = duration * len(chunk) / total
        cues.append((t, t + d, chunk))
        t += d
    return cues


def srt(cues: list[tuple[float, float, str]]) -> str:
    def stamp(seconds: float) -> str:
        ms = int(round(seconds * 1000))
        h, ms = divmod(ms, 3_600_000)
        m, ms = divmod(ms, 60_000)
        s, ms = divmod(ms, 1000)
        return f"{h:02}:{m:02}:{s:02},{ms:03}"

    return "\n".join(f"{i}\n{stamp(a)} --> {stamp(b)}\n{text}\n" for i, (a, b, text) in enumerate(cues, 1))


def ken_burns(index: int, frames: int, width: int, height: int) -> str:
    """A slow zoom over a still, alternating in and out so cuts do not repeat.

    The still is upscaled first: zoompan moves in whole pixels, so on a
    frame-sized source a slow zoom visibly judders. Four times larger makes each
    step sub-pixel.
    """
    if index % 2 == 0:
        zoom = "min(zoom+0.0006,1.12)"
    else:
        zoom = "if(lte(on,1),1.12,max(zoom-0.0006,1.0))"
    return (
        f"scale={width * 4}:{height * 4},"
        f"zoompan=z='{zoom}':x='iw/2-(iw/zoom/2)':y='ih/2-(ih/zoom/2)'"
        f":d={frames}:s={width}x{height}:fps={FPS}"
    )


def caption_style(portrait: bool) -> str:
    # SRT is rendered on a 384x288 canvas scaled to the frame's height, so the
    # same number is far larger relative to a portrait frame's width.
    size = 11 if portrait else 17
    # Shorts, Reels and TikTok lay their own buttons and caption over the
    # bottom fifth of a portrait video; captions sit above that.
    margin = 60 if portrait else 26
    return (
        f"FontName=Helvetica,FontSize={size},Bold=1,PrimaryColour=&H00FFFFFF,"
        "OutlineColour=&H00000000,BackColour=&H80000000,BorderStyle=1,Outline=1.6,"
        f"Shadow=0,Alignment=2,MarginV={margin}"
    )


def _exe(path: str) -> bool:
    return bool(path) and os.path.isfile(path) and os.access(path, os.X_OK)


def capabilities() -> dict:
    motion = _exe(config.VIDEO_LTX_BIN)
    return {
        "ffmpeg": _exe(config.VIDEO_FFMPEG) and _exe(config.VIDEO_FFPROBE),
        "narration": _exe(config.VIDEO_TTS_BIN),
        "motion": motion,
        "motion_model": config.VIDEO_LTX_MODEL if motion else "",
        # This build can animate with Gemini Omni Flash when a job brings the
        # model and key; the platform reads this to know it may ask.
        "omni": True,
        "keyframe_model": config.VIDEO_KEYFRAME_MODEL,
        "tts_model": config.VIDEO_TTS_MODEL if _exe(config.VIDEO_TTS_BIN) else "",
        "voices": VOICES,
        "default_voice": config.VIDEO_DEFAULT_VOICE,
        "max_shots": config.VIDEO_MAX_SHOTS,
    }


def _tool_env() -> dict:
    env = dict(os.environ)
    # ltx-2-mlx shells out to `ffmpeg` by name. ffmpeg-full is keg-only (not on
    # PATH), and launchd's PATH is minimal anyway, so put ours first.
    env["PATH"] = f"{os.path.dirname(config.VIDEO_FFMPEG)}:{env.get('PATH', '/usr/bin:/bin')}"
    # Weights are installed ahead of time by install-video-tools.sh. Offline, a
    # missing model fails in a second with a clear error instead of starting a
    # 30 GB download inside somebody's render.
    env["HF_HUB_OFFLINE"] = "1"
    return env


# The tool the (single) render worker is running, so cancel() can stop a
# ten-minute LTX clip instead of waiting it out.
_current: dict = {"proc": None}


def _run(cmd: list[str], *, timeout: float, cwd: Path | None = None) -> str:
    """Run a tool; return its combined output, or raise with the end of it."""
    proc = subprocess.Popen(cmd, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            text=True, env=_tool_env())
    _current["proc"] = proc
    try:
        stdout, stderr = proc.communicate(timeout=timeout)
    except subprocess.TimeoutExpired as exc:
        proc.kill()
        proc.communicate()
        raise RenderError(f"{Path(cmd[0]).name} did not finish within {timeout:.0f}s") from exc
    finally:
        _current["proc"] = None
    output = f"{stdout}\n{stderr}".strip()
    if proc.returncode != 0:
        raise RenderError(f"{Path(cmd[0]).name} exited {proc.returncode}: {output[-600:]}")
    return output


def probe_seconds(path: Path) -> float:
    out = subprocess.run(
        [config.VIDEO_FFPROBE, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(path)],
        capture_output=True, text=True, timeout=60,
    )
    try:
        return float(out.stdout.strip())
    except ValueError as exc:
        raise RenderError(f"could not read the length of {path.name}") from exc


class _Render:
    """One job's pipeline. Files live in the job's directory; nothing is shared."""

    def __init__(self, job: dict, workdir: Path, report, omni_api_key: str = "") -> None:
        req = job["request"]
        self.job = job
        self.dir = workdir
        self.report = report
        self.shots = req["shots"]
        self.style = req.get("style", "").strip()
        self.voice = req.get("voice") or config.VIDEO_DEFAULT_VOICE
        self.captions = req.get("captions", True)
        self.portrait = req.get("format") == "portrait"
        self.mw, self.mh, self.ow, self.oh = FORMATS["portrait" if self.portrait else "landscape"]
        seed = req.get("seed", -1)
        self.seed = seed if seed >= 0 else int(uuid.uuid4().int % (2**31 - 1))
        self.notes: list[str] = []
        self._choose_motion(req, omni_api_key)
        # Seconds of hosted video asked for and delivered: what Google bills.
        self.billed_seconds = 0
        self.kind = req.get("kind", "")
        self.product_name = (req.get("product_name") or "").strip()
        self.product_image_b64 = req.get("product_image") or ""
        self._product_still_path: Path | None = None
        # Shots that used the real product photo, so motion leaves them alone.
        self.product_shots: set[int] = set()

    def _choose_motion(self, req: dict, omni_api_key: str) -> None:
        """Pick who animates: Omni (hosted), LTX (this GPU), or nobody (stills)."""
        ltx = _exe(config.VIDEO_LTX_BIN)
        self.engine, self.omni_key, self.omni_model = "", "", ""
        if not req.get("motion", True):
            pass
        elif req.get("motion_engine") == "omni":
            model = (req.get("omni_model") or "").strip()
            if model and omni_api_key:
                self.engine, self.omni_key, self.omni_model = "omni", omni_api_key, model
            else:
                # The key is held in memory only, so a job resumed after a
                # service restart no longer has it.
                why = "no model was named" if not model else "its key is gone after a service restart"
                fallback = "LTX on the workstation" if ltx else "still pictures"
                self.notes.append(f"Gemini Omni Flash could not be used ({why}); animated with {fallback} instead")
                self.engine = "ltx" if ltx else ""
        elif ltx:
            self.engine = "ltx"
        self.motion = bool(self.engine)

    @property
    def motion_model(self) -> str:
        return {"omni": self.omni_model, "ltx": config.VIDEO_LTX_MODEL}.get(self.engine, "")

    def _progress(self, start: float, end: float, i: int, stage: str, message: str) -> None:
        # Every step of every stage reports progress first, so this is also
        # where a cancel is noticed.
        if self.job.get("cancel_requested"):
            raise Cancelled("cancelled")
        n = len(self.shots)
        self.report(stage=stage, message=message, progress=round(start + (end - start) * i / n, 3))

    def run(self) -> Path:
        if not (_exe(config.VIDEO_FFMPEG) and _exe(config.VIDEO_FFPROBE)):
            raise RenderError(f"ffmpeg is not installed at {config.VIDEO_FFMPEG} — run install-video-tools.sh")
        if not _exe(config.VIDEO_TTS_BIN):
            raise RenderError(f"narration (mlx-audio) is not installed at {config.VIDEO_TTS_BIN} — run install-video-tools.sh")

        seconds = self.narrate()
        self.keyframes()
        clips = self.animate(seconds) if self.motion else [None] * len(self.shots)
        return self.assemble(seconds, clips)

    def narrate(self) -> list[float]:
        lengths = []
        for i, shot in enumerate(self.shots):
            self._progress(0.0, 0.05, i, "narration", f"Recording narration {i + 1} of {len(self.shots)}")
            out = self.dir / f"voice_{i:02d}"
            shutil.rmtree(out, ignore_errors=True)
            out.mkdir()
            text = shot["narration"]
            if self.voice.startswith("h"):
                # Kokoro's Hindi front end (espeak) does not chunk, and
                # truncates long input; one sentence per line it handles.
                text = re.sub(r"([।.!?])\s+", "\\1\n", text)
            said = _run([
                config.VIDEO_TTS_BIN, "--model", config.VIDEO_TTS_MODEL,
                "--voice", self.voice, "--lang_code", self.voice[0],
                "--text", text, "--output_path", str(out),
                "--file_prefix", "voice", "--audio_format", "wav", "--join_audio",
            ], timeout=600)
            wavs = sorted(out.glob("*.wav"))
            if not wavs:
                # mlx-audio reports a model or voice it cannot load and still
                # exits 0, so its output is the only place the reason is.
                raise RenderError(f"narration for shot {i + 1} produced no audio: {said[-400:]}")
            wav = self.dir / f"voice_{i:02d}.wav"
            if len(wavs) == 1:
                wavs[0].replace(wav)
            else:
                # Older mlx-audio ignores --join_audio and writes one file per
                # sentence; join them here so a shot has one narration track.
                listing = out / "list.txt"
                listing.write_text("".join(f"file '{w.name}'\n" for w in wavs))
                _run([config.VIDEO_FFMPEG, "-y", "-f", "concat", "-safe", "0", "-i", "list.txt", str(wav)],
                     timeout=120, cwd=out)
            shutil.rmtree(out, ignore_errors=True)
            lengths.append(probe_seconds(wav))
        return lengths

    def _visual(self, shot: dict) -> str:
        visual = shot["visual"].strip().rstrip(".")
        return f"{visual}. {self.style}" if self.style else visual

    def _product_still(self) -> Path | None:
        """The uploaded product photo, fitted to the keyframe size, or None.

        Built once and reused: a product video shows the same real photo in
        every hero shot so the product looks identical throughout. ffmpeg does
        the fit (contain + white pad) so there is no Pillow dependency.
        """
        if not self.product_image_b64:
            return None
        if self._product_still_path is not None:
            return self._product_still_path
        try:
            raw = base64.b64decode(self.product_image_b64)
            (self.dir / "product_src").write_bytes(raw)
            vf = (f"scale={self.mw}:{self.mh}:force_original_aspect_ratio=decrease,"
                  f"pad={self.mw}:{self.mh}:(ow-iw)/2:(oh-ih)/2:color=white")
            _run([config.VIDEO_FFMPEG, "-y", "-i", "product_src", "-vf", vf, "-frames:v", "1", "product.png"],
                 timeout=120, cwd=self.dir)
        except Exception as exc:  # noqa: BLE001 — a bad photo degrades to a drawn product, never fails the video
            logger.warning("video %s: product photo unusable, drawing instead: %s", self.job["id"], exc)
            self.notes.append(f"product photo could not be used ({str(exc)[:160]}); the product was drawn instead")
            self.product_image_b64 = ""
            return None
        self._product_still_path = self.dir / "product.png"
        return self._product_still_path

    def keyframes(self) -> None:
        name = config.VIDEO_KEYFRAME_MODEL
        end = 0.35 if self.motion else 0.80
        product = self._product_still()
        for i, shot in enumerate(self.shots):
            self._progress(0.05, end, i, "keyframes", f"Drawing shot {i + 1} of {len(self.shots)}")
            dest = self.dir / f"still_{i:02d}.png"
            if product is not None and shot.get("shows_product"):
                shutil.copyfile(product, dest)
                self.product_shots.add(i)
                continue
            for attempt in range(3):
                try:
                    result = generator.generate(
                        prompt=self._visual(shot), model_name=name,
                        width=self.mw, height=self.mh, steps=models.default_steps(name),
                        seed=self.seed + i, guidance=None, negative_prompt="",
                    )
                    break
                except GenerationBusy:
                    # Image requests queued ahead of this still; they are
                    # short, so waiting again is right, not failing a video.
                    if attempt == 2:
                        raise
            dest.write_bytes(base64.b64decode(result.image_base64))

    def animate(self, seconds: list[float]) -> list[Path | None]:
        if self.engine == "omni":
            return self.animate_omni(seconds)
        return self.animate_ltx(seconds)

    def animate_omni(self, seconds: list[float]) -> list[Path | None]:
        """Animate every shot with Gemini Omni Flash, a few at a time.

        Hosted, so the GPU lock is not taken: a cover image need not wait. A
        shot that fails keeps its still, as with LTX.
        """
        clips: list[Path | None] = [None] * len(self.shots)
        todo = [i for i in range(len(self.shots)) if i not in self.product_shots]
        done = len(self.shots) - len(todo)
        self._progress(0.35, 0.90, done, "motion", f"Animating {len(todo)} shots with Gemini Omni Flash")
        pool = ThreadPoolExecutor(max_workers=config.VIDEO_OMNI_CONCURRENCY, thread_name_prefix="omni")
        try:
            pending = {pool.submit(self._omni_clip, i, seconds[i]): i for i in todo}
            while pending:
                finished, _ = wait(pending, timeout=5, return_when=FIRST_COMPLETED)
                for fut in finished:
                    i = pending.pop(fut)
                    try:
                        clips[i], billed = fut.result()
                        self.billed_seconds += billed
                    except RenderError as exc:
                        logger.warning("video %s: shot %d Omni failed, using a still: %s", self.job["id"], i + 1, exc)
                        self.notes.append(f"shot {i + 1}: Gemini Omni Flash failed, used a still ({str(exc)[:160]})")
                    done += 1
                # Raises Cancelled when the job was cancelled meanwhile.
                self._progress(0.35, 0.90, done, "motion", f"Animated {done} of {len(self.shots)} shots with Gemini Omni Flash")
        finally:
            # On cancel, drop the clips not yet asked for; ones in flight end
            # on their own and are ignored.
            pool.shutdown(wait=False, cancel_futures=True)
        return clips

    def _omni_clip(self, i: int, narration_seconds: float) -> tuple[Path, int]:
        still = base64.b64encode((self.dir / f"still_{i:02d}.png").read_bytes()).decode()
        secs = omni_seconds(shot_seconds(narration_seconds))
        body = omni_request(self.omni_model, still, omni_prompt(self._visual(self.shots[i])), self.portrait, secs)
        last: RenderError | None = None
        for attempt in range(2):
            if self.job.get("cancel_requested"):
                raise RenderError("cancelled")
            try:
                data = omni_generate(self.omni_key, body)
                clip = self.dir / f"clip_{i:02d}.mp4"
                clip.write_bytes(data)
                return clip, secs
            except RenderError as exc:
                last = exc
                # A refusal or a bad request will not change on a retry; a
                # busy or flaky service may.
                if not re.search(r"returned (429|5\d\d)|could not reach", str(exc)) or attempt:
                    break
                time.sleep(10)
        raise last if last else RenderError("Omni failed")

    def animate_ltx(self, seconds: list[float]) -> list[Path | None]:
        clips: list[Path | None] = []
        for i, shot in enumerate(self.shots):
            self._progress(0.35, 0.90, i, "motion", f"Animating shot {i + 1} of {len(self.shots)}")
            if i in self.product_shots:
                # Keep the real product undistorted: the assembly step gives it
                # a ken-burns move over the photo, not an LTX pass that warps it.
                clips.append(None)
                continue
            clip = self.dir / f"clip_{i:02d}.mp4"
            prompt = f"{self._visual(shot)}. Natural, subtle motion; steady cinematic camera."
            cmd = [
                config.VIDEO_LTX_BIN, "generate", "--prompt", prompt, "--output", str(clip),
                "--model", config.VIDEO_LTX_MODEL,
                "--image", str(self.dir / f"still_{i:02d}.png"), "0", "1.0",
                "--height", str(self.mh), "--width", str(self.mw),
                "--frames", str(clip_frames(shot_seconds(seconds[i]))), "--frame-rate", str(FPS),
                "--seed", str(self.seed + i), "--no-audio", "--quiet", *config.VIDEO_LTX_ARGS,
            ]
            try:
                with generator.exclusive_gpu():
                    _run(cmd, timeout=config.VIDEO_CLIP_TIMEOUT)
                # threading.Lock is not fair: without a pause this thread takes
                # the GPU straight back for the next clip, and a cover image
                # that waited through this one would wait through them all.
                time.sleep(1)
                if not clip.exists() or clip.stat().st_size == 0:
                    raise RenderError("no clip was written")
                clips.append(clip)
            except RenderError as exc:
                if self.job.get("cancel_requested"):
                    raise Cancelled("cancelled") from exc
                logger.warning("video %s: shot %d motion failed, using a still: %s", self.job["id"], i + 1, exc)
                self.notes.append(f"shot {i + 1}: animation failed, used a still ({str(exc)[:160]})")
                clips.append(None)
        return clips

    def assemble(self, seconds: list[float], clips: list[Path | None]) -> Path:
        start = 0.90 if self.motion else 0.80
        parts = []
        for i, shot in enumerate(self.shots):
            self._progress(start, 1.0, i, "assembly", f"Editing shot {i + 1} of {len(self.shots)}")
            length = shot_seconds(seconds[i])
            frames = math.ceil(length * FPS)
            part = self.dir / f"shot_{i:02d}.mp4"

            if clips[i] is not None:
                # Freeze the clip's last frame for any narration it does not
                # cover; -t below trims whatever is left over.
                inputs = ["-i", clips[i].name]
                video = (f"[0:v]fps={FPS},scale={self.ow}:{self.oh}:flags=lanczos,setsar=1,"
                         f"tpad=stop_mode=clone:stop_duration={length:.2f}")
            else:
                inputs = ["-i", f"still_{i:02d}.png"]
                video = f"[0:v]{ken_burns(i, frames, self.ow, self.oh)},setsar=1"
            video += f",format=yuv420p,fade=t=in:st=0:d={FADE},fade=t=out:st={length - FADE:.2f}:d={FADE}"

            if self.captions:
                cues = caption_cues(shot["narration"], AUDIO_LEAD, seconds[i], max_words=5 if self.portrait else 7)
                (self.dir / f"shot_{i:02d}.srt").write_text(srt(cues))
                # Relative path, because the subtitles filter has its own
                # escaping rules for ':' and quotes; ffmpeg runs in the job dir.
                video += f",subtitles=shot_{i:02d}.srt:force_style='{caption_style(self.portrait)}'"
            video += "[v]"

            delay = int(AUDIO_LEAD * 1000)
            audio = (f"[1:a]aresample=48000,adelay={delay}:all=1,apad,"
                     f"afade=t=out:st={length - FADE:.2f}:d={FADE}[a]")
            _run([
                config.VIDEO_FFMPEG, "-y", *inputs, "-i", f"voice_{i:02d}.wav",
                "-filter_complex", f"{video};{audio}", "-map", "[v]", "-map", "[a]",
                "-t", f"{length:.2f}", "-r", str(FPS),
                "-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-pix_fmt", "yuv420p",
                "-c:a", "aac", "-b:a", "160k", "-ac", "2",
                part.name,
            ], timeout=900, cwd=self.dir)
            parts.append(part)

        (self.dir / "parts.txt").write_text("".join(f"file '{p.name}'\n" for p in parts))
        final = self.dir / "video.mp4"
        # Every part was encoded with identical settings, so the picture joins
        # without a second encode. The narration is brought to -16 LUFS, web
        # video's usual loudness: Kokoro came out at -23.5, quiet beside
        # anything else a viewer plays (int, 2026-11-17).
        _run([config.VIDEO_FFMPEG, "-y", "-f", "concat", "-safe", "0", "-i", "parts.txt",
              "-c:v", "copy", "-af", "loudnorm=I=-16:TP=-1.5:LRA=11,aresample=48000",
              "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart", final.name], timeout=600, cwd=self.dir)
        return final


class VideoRenderer:
    """The job queue: persistence, the single render worker, and cleanup."""

    def __init__(self, root: str | Path) -> None:
        self.root = Path(root)
        self._jobs: dict[str, dict] = {}
        self._lock = threading.Lock()
        self._queue: queue.Queue[str] = queue.Queue()
        self._thread: threading.Thread | None = None
        # Per-job hosted-motion keys, by job id. Memory only, dropped when the
        # job ends: a restart forgets them and those jobs animate locally.
        self._secrets: dict[str, str] = {}

    def start(self) -> None:
        if self._thread is not None:
            return
        self._load()
        self._thread = threading.Thread(target=self._work, name="video-render", daemon=True)
        self._thread.start()

    def _load(self) -> None:
        """Read jobs back from disk; requeue the ones a restart interrupted."""
        self.root.mkdir(parents=True, exist_ok=True)
        for path in sorted(self.root.glob("*/job.json"), key=lambda p: p.stat().st_mtime):
            try:
                job = json.loads(path.read_text())
            except (OSError, ValueError):
                continue
            if job.get("status") in (QUEUED, RUNNING):
                if job.get("cancel_requested"):
                    job.update(status=CANCELLED, stage="cancelled", error="cancelled", finished_at=time.time())
                elif job.get("attempts", 0) >= config.VIDEO_MAX_ATTEMPTS:
                    job.update(status=FAILED, stage="failed", finished_at=time.time(),
                               error="interrupted by a service restart too many times")
                else:
                    job.update(status=QUEUED, stage="queued", message="requeued after a service restart")
                    self._queue.put(job["id"])
                self._save(job)
            self._jobs[job["id"]] = job

    def _save(self, job: dict) -> None:
        workdir = self.root / job["id"]
        workdir.mkdir(parents=True, exist_ok=True)
        tmp = workdir / "job.json.tmp"
        tmp.write_text(json.dumps(job))
        tmp.replace(workdir / "job.json")

    def _update(self, job: dict, **fields) -> None:
        with self._lock:
            job.update(fields)
            self._save(job)

    def submit(self, request: dict, omni_api_key: str = "") -> tuple[dict, bool]:
        """Queue a render. A repeated id returns the existing job (created=False).

        omni_api_key is held in memory for this job only: never in the job,
        which is written to disk and returned on every read.
        """
        self.prune()
        request = {k: v for k, v in request.items() if k != "omni_api_key"}
        job_id = request.get("id") or str(uuid.uuid4())
        with self._lock:
            if (existing := self._jobs.get(job_id)) is not None:
                return existing, False
            if omni_api_key:
                self._secrets[job_id] = omni_api_key
            waiting = sum(1 for j in self._jobs.values() if j["status"] in (QUEUED, RUNNING))
            if waiting > config.VIDEO_MAX_QUEUE:
                raise QueueFull(f"{waiting} videos are already queued or rendering — try again later")
            job = {
                "id": job_id, "status": QUEUED, "stage": "queued", "progress": 0.0,
                "message": "waiting for the GPU", "error": "", "notes": [],
                "created_at": time.time(), "started_at": None, "finished_at": None,
                "attempts": 0, "duration_seconds": 0.0, "shots": len(request["shots"]),
                "title": request.get("title", ""),
                "motion_model": "", "ref": request.get("ref") or {}, "request": request,
                "claim_holder": "", "claim_until": 0.0,
            }
            # Saved before it is listed: a job that could not be written must
            # not be reported as queued and then never run.
            self._save(job)
            self._jobs[job_id] = job
        self._queue.put(job_id)
        return job, True

    def get(self, job_id: str) -> dict | None:
        return self._jobs.get(job_id)

    def claim(self, job_id: str, holder: str, lease_seconds: float) -> bool | None:
        """Grant one caller the right to collect a finished video, for a lease.

        Several API replicas can follow the same render after a deploy. The
        first to claim it collects it; the others stand down. A lease rather
        than a flag, so a collector that dies mid-way does not strand the
        video: once the lease runs out, the next one may claim it. None means
        there is no finished job to claim.
        """
        with self._lock:
            job = self._jobs.get(job_id)
            if job is None or job["status"] != DONE:
                return None
            now = time.time()
            if job.get("claim_until", 0) > now and job.get("claim_holder") != holder:
                return False
            job.update(claim_holder=holder, claim_until=now + lease_seconds)
            self._save(job)
            return True

    def cancel(self, job_id: str) -> dict | None:
        """Stop a render nobody will collect (its task was launched again).

        A queued job is cancelled on the spot. A running one is flagged and its
        current tool is killed; the worker stops at the next step. A finished
        job is left as it is. None means there is no such job.
        """
        proc = None
        with self._lock:
            job = self._jobs.get(job_id)
            if job is None:
                return None
            if job["status"] == QUEUED:
                job.update(status=CANCELLED, stage="cancelled", error="cancelled", finished_at=time.time())
                self._save(job)
                self._secrets.pop(job_id, None)
            elif job["status"] == RUNNING:
                job["cancel_requested"] = True
                self._save(job)
                proc = _current["proc"]
        if proc is not None:
            proc.kill()
        return job

    def list(self) -> list[dict]:
        return sorted(self._jobs.values(), key=lambda j: j["created_at"], reverse=True)

    def file(self, job_id: str) -> Path | None:
        job = self._jobs.get(job_id)
        if job is None or job["status"] != DONE:
            return None
        path = self.root / job_id / "video.mp4"
        return path if path.exists() else None

    def prune(self) -> None:
        cutoff = time.time() - config.VIDEO_KEEP_DAYS * 86400
        with self._lock:
            stale = [j for j in self._jobs.values()
                     if j["status"] in (DONE, FAILED, CANCELLED) and (j.get("finished_at") or 0) < cutoff]
            for job in stale:
                del self._jobs[job["id"]]
        for job in stale:
            shutil.rmtree(self.root / job["id"], ignore_errors=True)

    def _work(self) -> None:
        while True:
            job_id = self._queue.get()
            job = self._jobs.get(job_id)
            if job is None or job["status"] != QUEUED:
                continue
            self._update(job, status=RUNNING, stage="starting", started_at=time.time(),
                         attempts=job.get("attempts", 0) + 1, error="")
            render = None
            try:
                with self._lock:
                    key = self._secrets.pop(job_id, "")
                render = _Render(job, self.root / job_id, lambda j=job, **kw: self._update(j, **kw),
                                 omni_api_key=key)
                del key
                final = render.run()
                self._update(job, status=DONE, stage="done", progress=1.0, message="ready",
                             finished_at=time.time(), duration_seconds=round(probe_seconds(final), 2),
                             notes=render.notes, motion_model=render.motion_model,
                             motion_provider="gemini" if render.engine == "omni" else
                             ("workstation" if render.engine else ""),
                             billed_seconds=render.billed_seconds)
                logger.info("video %s done in %.0fs", job_id, time.time() - job["started_at"])
            except Exception as exc:  # noqa: BLE001 — every failure ends the job, never the worker
                if job.get("cancel_requested"):
                    logger.info("video %s cancelled", job_id)
                    self._update(job, status=CANCELLED, stage="cancelled", finished_at=time.time(),
                                 error="cancelled", notes=render.notes if render else [])
                    continue
                logger.exception("video %s failed", job_id)
                self._update(job, status=FAILED, stage="failed", finished_at=time.time(),
                             error=str(exc)[:1000], notes=render.notes if render else [])


def public(job: dict) -> dict:
    """A job as the API returns it: everything but the request it was made from."""
    return {k: v for k, v in job.items() if k != "request"}


renderer = VideoRenderer(config.VIDEO_DIR)
