"""The speech models. All run on our own machine."""

import asyncio
import os
import re
import threading
from collections.abc import AsyncIterator

import aiohttp
import numpy as np

from app import audio, config
from app.spoken import spoken

# onnxruntime reports its use to Microsoft unless this is set before it loads.
os.environ.setdefault("ORT_DISABLE_TELEMETRY", "1")

# What Whisper writes for noise and silence.
_NOISE = re.compile(r"[\[(*♪][^\])*♪]*[\])*♪]")
# Seconds of voice in a word said quickly.
_WORD = 0.15
_PHANTOM = {"you", "thank you", "thanks for watching", "bye", ""}


class WhisperSTT:
    """A client for whisper.cpp's whisper-server."""

    def __init__(self, http: aiohttp.ClientSession, url: str = config.STT_URL) -> None:
        self.http, self.url = http, url

    async def transcribe(self, pcm: np.ndarray, hint: str = "", voiced: float = 0.0) -> str:
        """hint is what callers are likely to say, to choose between words that
        sound alike. voiced is how many seconds of pcm sounded like a voice."""
        text = await self._ask(pcm, hint)
        # Given noise, Whisper reads the hint back. Without it, noise comes out
        # as nothing, and speech as something, if not always the right words.
        # Enough voice for that many words is proof already, and quicker.
        said = _plain(text)
        if hint and f" {said} " in f" {_plain(hint)} " and voiced < _WORD * len(said.split()):
            if not _plain(await self._ask(pcm, "")):
                return ""
        # Very short sounds are where Whisper makes things up.
        if len(pcm) < 0.6 * audio.RATE and text.lower().strip(" .!") in _PHANTOM:
            return ""
        return text

    async def _ask(self, pcm: np.ndarray, hint: str) -> str:
        form = aiohttp.FormData()
        form.add_field("file", audio.wav(pcm), filename="a.wav", content_type="audio/wav")
        form.add_field("response_format", "json")
        form.add_field("temperature", "0")
        if hint:
            form.add_field("prompt", hint)
        # Whisper always works through 30 s; half that is plenty for most
        # turns and quicker. Longer speech needs the whole window.
        if len(pcm) < 14 * audio.RATE:
            form.add_field("audio_ctx", "768")
        async with self.http.post(self.url, data=form, timeout=aiohttp.ClientTimeout(total=8)) as r:
            r.raise_for_status()
            text = (await r.json(content_type=None)).get("text", "")
        return " ".join(_NOISE.sub(" ", text).split())


def _plain(text: str) -> str:
    return " ".join(re.findall(r"[a-z0-9']+", text.lower()))


class PocketTTS:
    """Pocket TTS, streaming. One sentence is made at a time."""

    def __init__(self) -> None:
        import torch
        from pocket_tts import TTSModel

        torch.set_num_threads(config.TTS_THREADS)
        self.model = TTSModel.load_model()
        if self.model.sample_rate != 24000:
            raise RuntimeError(f"unexpected TTS rate {self.model.sample_rate}")
        self.voices: dict[str, object] = {}
        self.lock = threading.Lock()
        for name in {config.TTS_VOICE, *config.TTS_VOICES}:
            self.voices[name] = self.model.get_state_for_audio_prompt(name)
        for _ in self.model.generate_audio_stream(self._voice(""), "Hello there."):
            pass

    def _voice(self, name: str):
        return self.voices.get(name) or self.voices[config.TTS_VOICE]

    async def stream(self, text: str, voice: str) -> AsyncIterator[bytes]:
        text = spoken(text)
        loop = asyncio.get_running_loop()
        q: asyncio.Queue[bytes | Exception | None] = asyncio.Queue()
        stop = threading.Event()

        def run() -> None:
            end: Exception | None = None
            try:
                with self.lock:
                    down, trim = audio.Downsampler(), audio.TrimStart()
                    if not stop.is_set():
                        for chunk in self.model.generate_audio_stream(self._voice(voice), text):
                            if stop.is_set():
                                break
                            data = trim.feed(down.feed(chunk.numpy()))
                            loop.call_soon_threadsafe(q.put_nowait, data)
            except Exception as e:  # noqa: BLE001 - handed to the reader
                end = e
            try:
                loop.call_soon_threadsafe(q.put_nowait, end)
            except RuntimeError:  # the loop has closed
                pass

        threading.Thread(target=run, daemon=True).start()
        try:
            while (item := await q.get()) is not None:
                if isinstance(item, Exception):
                    raise item
                yield item
        finally:
            stop.set()


class SileroVAD:
    """Says how likely each 32 ms of audio is speech. One per call."""

    WINDOW = 256

    def __init__(self) -> None:
        import torch
        from silero_vad import load_silero_vad

        self.torch = torch
        self.model = load_silero_vad(onnx=True)

    def __call__(self, pcm: np.ndarray) -> float:
        x = self.torch.from_numpy(pcm.astype(np.float32) / 32768)
        return float(self.model(x, audio.RATE))
