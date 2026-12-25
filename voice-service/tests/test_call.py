import asyncio
import base64
import json

import numpy as np
import pytest
from aiohttp.test_utils import TestClient, TestServer

from app import audio, config, main
from app.api import APIError
from app.call import Call, heard

LOUD = audio.pcm_to_ulaw(np.full(160, 8000, np.int16))
QUIET = b"\xff" * 160


class FakeVAD:
    def __call__(self, pcm):
        return 1.0 if abs(pcm.astype(int)).mean() > 1000 else 0.0


class FakeSTT:
    def __init__(self, *texts):
        self.texts, self.calls = list(texts), 0

    async def transcribe(self, pcm, hint="", voiced=0.0):
        self.calls += 1
        await asyncio.sleep(0.01)
        return self.texts[0] if self.texts else ""


class FakeTTS:
    """100 ms of sound a word."""

    def __init__(self):
        self.spoke = []

    async def stream(self, text, voice):
        self.spoke.append(text)
        for _ in text.split():
            await asyncio.sleep(0)
            yield LOUD * 5


class FakeAPI:
    def __init__(self, *replies):
        self.replies = list(replies)
        self.turns, self.notes, self.ended, self.cancelled = [], [], [], 0
        self.start_error = None

    async def start(self, dialled, caller, channel):
        if self.start_error:
            raise self.start_error
        self.started = (dialled, caller, channel)
        return {"token": "t", "greeting": "Hello.", "voice": "", "max_call_seconds": 600,
                "still_there": "Still there?", "silent_bye": "Bye then.", "time_up": "Time up."}

    async def turn(self, token, turn, text="", key=""):
        self.turns.append((turn, text, key))
        reply = self.replies.pop(0)
        if isinstance(reply, Exception):
            raise reply
        try:
            for ev in reply:
                if ev == "wait":
                    await asyncio.sleep(30)
                    continue
                yield ev
        except (asyncio.CancelledError, GeneratorExit):
            self.cancelled += 1
            raise
        yield {"type": "done"}

    async def note(self, token, **body):
        self.notes.append(body)

    async def end(self, token, reason):
        self.ended.append(reason)


def say(text):
    return {"type": "say", "text": text}


class Line:
    """The phone line: feeds sound in real time and records what comes back."""

    def __init__(self, api, stt):
        self.api, self.tts = api, FakeTTS()
        self.sent, self.commands = 0, []
        self.call = Call(api, stt, self.tts, FakeVAD(), self._audio, self._command)

    async def _audio(self, data):
        self.sent += len(data)

    async def _command(self, name):
        self.commands.append(name)

    async def speak(self, ms, frame=LOUD):
        for _ in range(ms // 20):
            await self.call.hear(frame)
            await asyncio.sleep(0.02)

    async def quiet(self, ms):
        await self.speak(ms, QUIET)


@pytest.fixture(autouse=True)
def quick(monkeypatch):
    monkeypatch.setattr(config, "IDLE", 60)


async def ready(api, *texts):
    line = Line(api, FakeSTT(*texts))
    await line.call.start("100", "07700900123", "ch")
    await asyncio.sleep(0.15)
    return line


async def test_a_question_is_answered():
    api = FakeAPI([say("We open at eight."), say("See you.")])
    line = await ready(api, "When do you open?")
    await line.speak(400)
    await line.quiet(900)
    assert api.turns == [(1, "When do you open?", "")]
    assert line.tts.spoke == ["Hello.", "We open at eight.", "See you."]
    assert {"stt_ms", "model_ms", "tts_ms", "response_ms"} <= set(line.call.latencies[0])
    await line.call.close()
    assert api.ended == ["caller"]


async def test_speaking_over_the_reply_stops_it():
    api = FakeAPI([say("one two three four five six seven eight nine ten " * 4), "wait"], [say("Sure.")])
    line = await ready(api, "Tell me everything")
    await line.speak(400)
    await line.quiet(1000)
    assert line.call.busy()
    before = len(line.commands)
    await line.speak(600)
    assert line.commands[before:] == ["FLUSH_MEDIA"], "the reply was not cut"
    assert api.cancelled == 1, "the model was left running"
    sent = line.sent
    await line.speak(200)
    assert line.sent == sent, "still talking over the caller"
    note = next(n for n in api.notes if "heard" in n)
    assert note["turn"] == 1 and 1 <= len(note["heard"].split()) < 20
    await line.quiet(900)
    assert [t[0] for t in api.turns] == [1, 2]
    await line.call.close()


async def test_a_cough_does_not_stop_the_reply():
    api = FakeAPI([say("one two three four five six seven eight nine ten " * 3)])
    line = await ready(api, "Hi")
    await line.speak(400)
    await line.quiet(900)
    await line.speak(100)
    await line.quiet(900)
    assert "FLUSH_MEDIA" not in line.commands and len(api.turns) == 1
    await line.call.close()


@pytest.mark.parametrize("noise", ["", "Mm.", "Uh, hmm."])
async def test_a_noise_does_not_lose_the_rest_of_the_reply(noise):
    long = "one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen"
    api = FakeAPI([say("First."), say(long), say("Last.")])
    line = await ready(api, "Tell me")
    await line.speak(400)
    await line.quiet(1000)
    line.call.stt.texts = [noise]
    await line.speak(600)
    assert line.commands[-1] == "FLUSH_MEDIA"
    await line.quiet(900)
    await asyncio.sleep(1.5)
    assert len(api.turns) == 1, "the noise was sent as a question"
    assert line.tts.spoke[-2:] == [long, "Last."]
    assert api.notes[-1]["heard"] == f"First. {long} Last."
    await line.call.close()


async def test_a_short_answer_over_the_reply_is_still_a_turn():
    api = FakeAPI([say("one two three four five six seven eight nine ten " * 3)], [say("Fine.")])
    line = await ready(api, "Tell me")
    await line.speak(400)
    await line.quiet(900)
    line.call.stt.texts = ["No."]
    await line.speak(600)
    await line.quiet(900)
    assert api.turns[-1] == (2, "No.", "") and line.tts.spoke[-1] == "Fine."
    await line.call.close()


@pytest.mark.parametrize("said,turns", [("No.", 2), ("Mm.", 1), ("", 1)])
async def test_something_short_over_the_reply(said, turns):
    api = FakeAPI([say("one two three four five six seven eight nine ten " * 5)], [say("Fine.")])
    line = await ready(api, "Tell me")
    await line.speak(400)
    await line.quiet(900)
    line.call.stt.texts = [said]
    await line.speak(300)
    await line.quiet(900)
    assert len(api.turns) == turns and ("FLUSH_MEDIA" in line.commands) == (turns == 2)
    await line.call.close()


async def test_a_pause_mid_sentence_is_one_turn():
    api = FakeAPI(["wait"], [say("Sixty five pounds.")])
    line = await ready(api, "I'd like to know")
    await line.speak(400)
    await line.quiet(750)  # taken as the end; the model is thinking
    line.call.stt.texts = ["what a visit costs"]
    await line.speak(400)
    await line.quiet(900)
    assert api.turns == [(1, "I'd like to know", ""), (1, "I'd like to know what a visit costs", "")]
    await line.call.close()


async def test_noise_is_not_a_turn():
    api = FakeAPI()
    line = await ready(api, "")
    await line.speak(200)
    await line.quiet(900)
    assert api.turns == [] and line.call.outcome == "failed" and not line.call.finished.is_set()
    await line.call.close()


async def test_zero_cuts_in_and_transfers():
    api = FakeAPI([say("long " * 50), "wait"], [say("Putting you through."), {"type": "transfer", "number": "+441132000000"}])
    line = await ready(api, "Hi")
    await line.speak(400)
    await line.quiet(900)
    await line.call.key("5")
    assert len(api.turns) == 1
    await line.call.key("0")
    await line.speak(400)  # talking now must not undo it
    await asyncio.wait_for(line.call.finished.wait(), 2)
    assert api.turns[1] == (2, "", "0")
    assert line.call.outcome == "transfer:+441132000000" and line.commands[-1] == "HANGUP"
    await line.call.close()


async def test_goodbye_hangs_up_after_it_is_heard():
    api = FakeAPI([say("Goodbye then caller."), {"type": "hangup"}])
    line = await ready(api, "Bye")
    await line.speak(400)
    await line.quiet(700)
    assert not line.call.finished.is_set()
    await asyncio.wait_for(line.call.finished.wait(), 2)
    assert line.call.outcome == "done"
    await line.call.close()
    assert api.ended == ["done"]


@pytest.mark.parametrize("broken", ["api", "tts", "stt"])
async def test_any_failure_leaves_for_the_recorded_message(broken):
    api = FakeAPI(APIError("down") if broken == "api" else [say("Hi.")])
    line = await ready(api, "Hi")

    async def boom(*_):
        raise RuntimeError("broken")
        yield

    async def boom2(*_):
        raise RuntimeError("broken")

    if broken == "tts":
        line.call.tts.stream = boom
    if broken == "stt":
        line.call.stt.transcribe = boom2
    await line.speak(400)
    await line.quiet(900)
    assert line.call.finished.is_set() and line.call.outcome == "failed"
    await line.call.close()


async def test_silence_asks_then_ends(monkeypatch):
    monkeypatch.setattr(config, "IDLE", 0.3)
    line = await ready(FakeAPI())
    await asyncio.wait_for(line.call.finished.wait(), 4)
    assert line.tts.spoke == ["Hello.", "Still there?", "Bye then."] and line.call.outcome == "done"
    await line.call.close()


async def test_longest_call():
    line = await ready(FakeAPI())
    line.call.info["max_call_seconds"] = 0.2
    await asyncio.wait_for(line.call.finished.wait(), 3)
    assert line.tts.spoke[-1] == "Time up." and line.call.outcome == "done"
    await line.call.close()


def test_heard_is_only_what_was_played():
    said = [("We open at eight.", 0, 1), ("And we close at five.", 1, 2), ("Not this.", 2, 3)]
    assert heard(said, 1.5) == "We open at eight. And we"


# ── through the websocket, as Asterisk sees it ──────────────────────────────


@pytest.fixture
async def service(monkeypatch):
    monkeypatch.setattr(config, "PASSWORD", "pw")
    api = FakeAPI([say("Bye."), {"type": "hangup"}])
    client = TestClient(TestServer(main.build(api, FakeSTT("bye"), FakeTTS(), FakeVAD)))
    await client.start_server()
    yield api, client
    await client.close()


AUTH = {"Authorization": "Basic " + base64.b64encode(b"asterisk:pw").decode()}


async def test_websocket_needs_the_password(service):
    _, client = service
    for h in ({}, {"Authorization": "Basic bm86bm8="}):
        assert (await client.get("/media?call=100||c", headers=h)).status == 401
        assert (await client.get("/outcome/c", headers=h)).status == 401


async def test_websocket_call_and_outcome(service):
    api, client = service
    ws = await client.ws_connect("/media?call=100|07700900123|c1", headers=AUTH, protocols=("media",))
    assert json.loads((await ws.receive()).data) == {"command": "START_MEDIA_BUFFERING"}
    await asyncio.sleep(0.2)

    async def talk():
        for frame in [LOUD] * 20 + [QUIET] * 60:
            await ws.send_bytes(frame)
            await asyncio.sleep(0.02)

    talking = asyncio.create_task(talk())
    while True:
        msg = await ws.receive(timeout=5)
        if msg.type.name == "TEXT" and "HANGUP" in msg.data:
            break
    # Asterisk asks as soon as we hang up, before the socket has closed.
    assert await (await client.get("/outcome/c1", headers=AUTH)).text() == "done"
    assert await (await client.get("/outcome/never-seen", headers=AUTH)).text() == "failed"
    talking.cancel()
    await ws.close()
    assert api.started == ("100", "07700900123", "c1")


async def test_websocket_api_down_closes_at_once(service):
    api, client = service
    api.start_error = APIError("down")
    ws = await client.ws_connect("/media?call=100||c2", headers=AUTH)
    while (await ws.receive(timeout=2)).type.name == "TEXT":
        pass
    assert ws.closed
    assert await (await client.get("/outcome/c2", headers=AUTH)).text() == "failed"


async def test_too_many_calls_are_turned_away(service, monkeypatch):
    _, client = service
    monkeypatch.setattr(config, "MAX_CALLS", 0)
    assert (await client.get("/media?call=100||c3", headers=AUTH)).status == 503


# ── thinking early ──────────────────────────────────────────────────────────


async def test_thinks_during_the_pause_but_speaks_after_it():
    api = FakeAPI([say("We open at eight.")])
    line = await ready(api, "When do you open?")
    await line.speak(400)
    sent = line.sent
    await line.quiet(420)
    assert len(api.turns) == 1 and line.sent == sent, "should be thinking, not talking"
    await line.quiet(400)
    assert line.sent > sent
    await line.call.close()


async def test_an_early_answer_is_dropped_if_they_carry_on():
    api = FakeAPI([say("Wrong.")], [say("Right.")])
    line = await ready(api, "How much")
    await line.speak(400)
    await line.quiet(420)
    line.call.stt.texts = ["How much is a visit?"]
    await line.speak(400)
    await line.quiet(900)
    assert api.turns == [(1, "How much", ""), (1, "How much is a visit?", "")]
    assert "Wrong." not in line.tts.spoke
    await line.call.close()


async def test_details_are_never_acted_on_early():
    api = FakeAPI([say("Is that right?"), {"type": "done", "expect": "confirm"}], [say("Saved.")])
    line = await ready(api, "Hi")
    await line.speak(400)
    await line.quiet(1000)
    line.call.expect = "confirm"
    line.call.stt.texts = ["Yes"]
    await line.speak(400)
    await line.quiet(420)
    assert len(api.turns) == 1
    await line.quiet(500)
    assert len(api.turns) == 2
    await line.call.close()


async def test_the_transcript_keeps_the_figures():
    api = FakeAPI([say("That is £1,250 for the work we talked about on the phone this morning.")])
    line = await ready(api, "How much?")
    await line.speak(400)
    await line.quiet(900)
    await line.speak(600)  # over the reply
    await asyncio.sleep(0.1)
    notes = [n["heard"] for n in api.notes if "heard" in n]
    assert notes and "£1,250" in " ".join(notes) and "thousand" not in " ".join(notes)
