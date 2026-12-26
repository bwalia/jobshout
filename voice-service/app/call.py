"""One phone call: listens, asks the API what to say, says it, and stops the
moment the caller speaks."""

import asyncio
import contextlib
import logging
import re
import time
from collections.abc import AsyncIterator

import numpy as np

from app import audio, config, turns
from app.api import API, APIError

log = logging.getLogger("voice")

# How far ahead audio is sent to Asterisk. It is flushed on an interruption.
AHEAD = 1.0
LONG_ANSWERS = {"phone", "caller_id", "body"}
# Sounds people make while listening. They are not a turn.
MURMUR = re.compile(r"\W*((m+|m+h+m+|h+m+|u+h+|u+m+|e+r+m*|a+h+|o+h+)\W*)*", re.IGNORECASE)


class Call:
    """Runs a call over send_audio(bytes) and command(name).

    outcome is what Asterisk should do when the call leaves us: "done",
    "transfer:<number>" or, for anything that went wrong, "failed", which
    plays the recorded message.
    """

    def __init__(self, api: API, stt, tts, vad, send_audio, command) -> None:
        self.api, self.stt, self.tts = api, stt, tts
        self.send_audio, self.command = send_audio, command
        self.turns = turns.TurnDetector(vad)
        self.outcome = "failed"
        self.finished = asyncio.Event()
        self.info: dict = {}
        self.turn = 0
        self.reply: asyncio.Task | None = None
        self.early: asyncio.Task | None = None
        # An answer being worked out before we are sure the caller has
        # finished: the event that lets it be spoken, and what to go back to.
        self.gate: asyncio.Event | None = None
        self.undo: tuple = ()
        self.expect = ""
        self.jobs: set[asyncio.Task] = set()
        self.play_end = 0.0
        self.said: list[tuple[str, float, float]] = []
        self.quiet_since = self.ended = time.monotonic()
        self.asked_there = False
        self.unanswered = ""
        self.cut_in = False
        # Lines fetched but not begun, those an interruption cut off, and what
        # of the reply had been heard whole before them.
        self.waiting: list[str] = []
        self.cut: list[str] = []
        self.heard = ""
        # Set once we are putting them through or out of time: nothing said
        # now changes that.
        self.committed = False
        self.carry = np.zeros(0, np.int16)
        self.latencies: list[dict] = []

    # ── life of the call ────────────────────────────────────────────────

    async def start(self, dialled: str, caller: str, channel: str) -> None:
        self.info = await self.api.start(dialled, caller, channel)
        self.started = time.monotonic()
        self._reply(self._lines(self.info["greeting"]))
        self._job(self._watch())

    async def close(self, reason: str = "caller") -> None:
        """The line has gone, or we are leaving it."""
        self.finished.set()
        await self._cancel(self.reply)
        await self._cancel(self.early)
        # Let notes land before the call is closed.
        me = asyncio.current_task()
        rest = [j for j in self.jobs if j is not me]
        if rest:
            await asyncio.wait(rest, timeout=2)
        if self.info:
            with contextlib.suppress(APIError):
                await self.api.end(self.info["token"], reason if self.outcome == "failed" else self.outcome.split(":")[0])

    async def _leave(self, outcome: str) -> None:
        """Ends the call from our side once everything said has been heard."""
        await self._heard_out()
        self.outcome = outcome
        self.finished.set()
        await self.command("HANGUP")

    def fail(self, why: Exception) -> None:
        log.error("call failed: %s: %s", type(why).__name__, why)
        self.outcome = "failed"
        self.finished.set()

    async def _watch(self) -> None:
        """Notices silence and the longest a call may last."""
        while not self.finished.is_set():
            await asyncio.sleep(0.25)
            now = time.monotonic()
            if self.info["max_call_seconds"] and now - self.started > self.info["max_call_seconds"]:
                self.committed = True
                await self._stop_talking()
                self._reply(self._lines(self.info["time_up"], then="done"))
                return
            if self.busy() or self.turns.active:
                self.quiet_since = now
            elif now - self.quiet_since > config.IDLE:
                self.quiet_since = now
                if self.asked_there:
                    self._reply(self._lines(self.info["silent_bye"], then="done"))
                else:
                    self.asked_there = True
                    self._reply(self._lines(self.info["still_there"]))

    # ── listening ───────────────────────────────────────────────────────

    def busy(self) -> bool:
        return (self.reply is not None and not self.reply.done()) or time.monotonic() < self.play_end

    async def hear(self, data: bytes) -> None:
        if self.finished.is_set() or self.committed:
            return
        playing = time.monotonic() < self.play_end
        self.turns.barge_in = config.BARGE_IN if playing else config.CARRY_ON
        for ev in self.turns.feed(audio.ulaw_to_pcm(data)):
            if ev == turns.BARGE and self.busy():
                await self._stop_talking()
            elif ev == turns.PAUSE:
                if self.busy():
                    continue
                self.early = asyncio.create_task(self._listen(self._words()))
                # Not while they are giving details: a "yes" acted on early
                # could save a message they are about to correct.
                if config.THINK_EARLY and not self.expect:
                    self.undo = (self.turn, self.unanswered, self.carry, self.cut_in, self.asked_there, self.cut)
                    self.gate = asyncio.Event()
                    self._reply(self._answer(self.early, self.gate))
            elif ev == turns.RESUME:
                if self.gate:
                    self.gate = None
                    await self._cancel(self.reply)
                    self.turn, self.unanswered, self.carry, self.cut_in, self.asked_there, self.cut = self.undo
                await self._cancel(self.early)
                self.early = None
            elif ev == turns.END and self.gate:
                self.ended = time.monotonic() - self.turns.quiet
                self.gate.set()
                self.gate = self.early = None
            elif ev == turns.END:
                # Too short to have stopped us talking: a cough, an "mm", or a
                # quick "no". The words tell which.
                if self.busy():
                    await self._cancel(self.early)
                    self.early = None
                    if self.turns.voiced_last >= config.CARRY_ON:
                        self._job(self._aside(self._words()))
                    continue
                self.ended = time.monotonic() - self.turns.quiet
                self._reply(self._answer(self.early))
                self.early = None

    async def _listen(self, words: np.ndarray) -> str:
        return await self.stt.transcribe(words, self.info.get("hint", ""), self.turns.voiced or self.turns.voiced_last)

    async def _aside(self, words: np.ndarray) -> None:
        """Something short said over the reply: a turn only if it was words."""
        reply = self.reply
        heard_as = asyncio.create_task(self._listen(words))
        try:
            text = await heard_as
        except Exception as e:  # noqa: BLE001 - the reply is still going out fine
            log.warning("an aside could not be transcribed: %s", type(e).__name__)
            return
        if MURMUR.fullmatch(text) or self.reply is not reply or self.turns.active or self.finished.is_set() or self.committed:
            return
        self.ended = time.monotonic()
        if self.busy():
            await self._stop_talking()
        self._reply(self._answer(heard_as))

    def _words(self) -> np.ndarray:
        return np.concatenate([self.carry, self.turns.audio()])

    async def key(self, digit: str) -> None:
        # Zero must work whatever else is going on. The rest do nothing.
        if self.finished.is_set() or self.committed or digit != "0":
            return
        await self._stop_talking()
        self.unanswered, self.gate = "", None
        self.carry, self.cut = self.carry[:0], []
        self.turn += 1
        self.ended = time.monotonic()
        self._reply(self._ask("", digit, {}))

    # ── speaking ────────────────────────────────────────────────────────

    def _reply(self, work) -> None:
        async def run() -> None:
            try:
                await work
            except asyncio.CancelledError:
                raise
            except Exception as e:  # noqa: BLE001 - any failure means the recorded message
                self.fail(e)

        self.reply = asyncio.create_task(run())

    async def _lines(self, text: str, then: str = "") -> None:
        self.said, self.waiting, self.heard = [], [], ""
        await self._say(text)
        if then:
            await self._leave(then)

    async def _answer(self, early: asyncio.Task | None, gate: asyncio.Event | None = None) -> None:
        t0 = time.monotonic()
        words, self.carry = self._words(), self.carry[:0]
        try:
            text = await early if early else await self._listen(words)
        except asyncio.CancelledError:
            self.carry = words  # they carried on: hear it all as one
            raise
        timings = {"stt_ms": _ms(time.monotonic() - t0)}
        cut_in, self.cut_in = self.cut_in, False
        cut, self.cut = self.cut, []
        if cut and not self.unanswered and MURMUR.fullmatch(text):
            await self._carry_on(cut, gate)
            return
        if not text and not cut_in and not self.unanswered:
            return  # a noise, not a turn
        self.asked_there = False
        if self.unanswered:
            text = f"{self.unanswered} {text}".strip()
        else:
            self.turn += 1
        self.unanswered = text
        await self._ask(text, "", timings, gate)

    async def _carry_on(self, lines: list[str], gate: asyncio.Event | None) -> None:
        """A noise stopped us, not the caller: say what they missed."""
        if gate:
            await gate.wait()
        self.said, self.waiting = [], list(lines)
        for line in lines:
            await self._say(line)
        if self.turn:
            self._job(self.api.note(self.info["token"], turn=self.turn, heard=" ".join([self.heard, *lines]).strip()))

    async def _ask(self, text: str, key: str, timings: dict, gate: asyncio.Event | None = None) -> None:
        self.said, self.waiting, self.heard = [], [], ""
        turn, sent = self.turn, time.monotonic()
        leave = ""
        first = True

        async def sentences() -> AsyncIterator[str]:
            nonlocal leave, first
            async with contextlib.aclosing(self.api.turn(self.info["token"], turn, text, key)) as events:
                async for ev in events:
                    if ev["type"] == "say":
                        if first:
                            timings["model_ms"] = _ms(time.monotonic() - sent)
                            first = False
                        yield ev["text"]
                    elif ev["type"] == "transfer":
                        leave = "transfer:" + ev["number"]
                    elif ev["type"] == "hangup":
                        leave = "done"
                    elif ev["type"] == "done":
                        self.expect = ev.get("expect", "")
                        long = self.expect in LONG_ANSWERS
                        self.turns.end_silence = config.END_SILENCE_LONG if long else config.END_SILENCE

        # Fetch the next sentence while this one is being spoken.
        q: asyncio.Queue = asyncio.Queue()

        async def fetch() -> None:
            try:
                async for s in sentences():
                    self.waiting.append(s)
                    q.put_nowait(s)
                q.put_nowait(None)
            except APIError as e:
                q.put_nowait(e)

        fetching = asyncio.create_task(fetch())
        try:
            if gate:
                await gate.wait()
            while (item := await q.get()) is not None:
                if isinstance(item, Exception):
                    raise item
                got = time.monotonic()
                self.committed = self.committed or leave.startswith("transfer")
                at = await self._say(item)
                if at and "response_ms" not in timings:
                    timings["tts_ms"] = _ms(at - got)
                    timings["response_ms"] = _ms(at - self.ended)
                    self.latencies.append(timings)
                    self._job(self.api.note(self.info["token"], turn=turn, timings=timings))
        finally:
            await self._cancel(fetching)
        if leave:
            self.committed = self.committed or leave.startswith("transfer")
            await self._leave(leave)

    async def _say(self, text: str) -> float:
        """Speaks one line; returns when its first sound was sent."""
        first = 0.0
        begin = 0.0
        async with contextlib.aclosing(self.tts.stream(text, self.info.get("voice", ""))) as chunks:
            async for chunk in chunks:
                if not chunk:
                    continue
                now = time.monotonic()
                if not first:
                    first, begin = now, max(now, self.play_end)
                    self.said.append((text, begin, begin))
                    if text in self.waiting:
                        self.waiting.remove(text)
                    self.unanswered = ""  # from here an interruption is a new turn
                self.play_end = max(now, self.play_end) + len(chunk) / audio.RATE
                self.said[-1] = (text, begin, self.play_end)
                await self.send_audio(chunk)
                if (ahead := self.play_end - time.monotonic()) > AHEAD:
                    await asyncio.sleep(ahead - AHEAD)
        return first

    async def _heard_out(self) -> None:
        while (left := self.play_end - time.monotonic()) > 0:
            await asyncio.sleep(left)

    async def _stop_talking(self) -> None:
        """The caller spoke over us: be quiet and remember what they heard."""
        now = time.monotonic()
        talking = now < self.play_end
        await self.command("FLUSH_MEDIA")
        self.play_end = 0.0
        await self._cancel(self.reply)
        if talking and self.said:
            self.cut_in = True
            self.cut = [text for text, _, end in self.said if end > now] + self.waiting
            self._job(self.api.note(self.info["token"], turn=self.turn, heard=f"{self.heard} {heard(self.said, now)}".strip()))
            self.heard = " ".join([self.heard, *(text for text, _, end in self.said if end <= now)]).strip()
        self.said = []

    # ── small things ────────────────────────────────────────────────────

    def _job(self, work) -> None:
        async def run() -> None:
            try:
                await work
            except APIError as e:
                log.warning("%s", e)

        t = asyncio.create_task(run())
        self.jobs.add(t)
        t.add_done_callback(self.jobs.discard)

    async def _cancel(self, task: asyncio.Task | None) -> None:
        if task and not task.done() and task is not asyncio.current_task():
            task.cancel()
            with contextlib.suppress(asyncio.CancelledError, Exception):
                await task


def heard(said: list[tuple[str, float, float]], now: float) -> str:
    """The words that had been played by now."""
    out = []
    for text, begin, end in said:
        if now >= end:
            out.append(text)
        elif now > begin:
            words = text.split()
            out.append(" ".join(words[: int(len(words) * (now - begin) / (end - begin))]))
    return " ".join(w for w in out if w)


def _ms(seconds: float) -> int:
    return round(seconds * 1000)
