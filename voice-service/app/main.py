"""The voice service: Asterisk connects here with each call's audio."""

import asyncio
import base64
import hmac
import json
import logging

import aiohttp
from aiohttp import web

from app import config
from app.api import API, APIError
from app.call import Call

log = logging.getLogger("voice")
CTX = web.AppKey("ctx", dict)
OUTCOME_TTL = 300


def allowed(request: web.Request) -> bool:
    want = "Basic " + base64.b64encode(f"{config.USER}:{config.PASSWORD}".encode()).decode()
    return hmac.compare_digest(request.headers.get("Authorization", "").encode(), want.encode())


async def media(request: web.Request) -> web.StreamResponse:
    if not allowed(request):
        raise web.HTTPUnauthorized
    ctx = request.app[CTX]
    dialled, caller, channel = (request.query.get("call", "").split("|") + ["", "", ""])[:3]
    if not channel:
        raise web.HTTPBadRequest
    if ctx["live"] >= config.MAX_CALLS:
        log.warning("busy: %d calls", ctx["live"])
        raise web.HTTPServiceUnavailable
    ctx["live"] += 1
    try:
        return await _media(request, ctx, dialled, caller, channel)
    finally:
        ctx["live"] -= 1


async def _media(request: web.Request, ctx: dict, dialled: str, caller: str, channel: str) -> web.StreamResponse:
    ws = web.WebSocketResponse(protocols=("media",), max_msg_size=0)
    await ws.prepare(request)

    async def send_audio(data: bytes) -> None:
        if not ws.closed:
            await ws.send_bytes(data)

    async def command(name: str) -> None:
        if not ws.closed:
            await ws.send_json({"command": name})

    call = Call(ctx["api"], ctx["stt"], ctx["tts"], ctx["vad"](), send_audio, command)
    ctx["calls"][channel] = call
    try:
        # Lets us send sound in any size; Asterisk frames and times it.
        await command("START_MEDIA_BUFFERING")
        await call.start(dialled, caller, channel)
        while not (call.finished.is_set() and call.outcome == "failed"):
            try:
                msg = await ws.receive(timeout=5)
            except TimeoutError:
                break  # audio never stops for this long while the line is up
            if msg.type == aiohttp.WSMsgType.BINARY:
                await call.hear(msg.data)
            elif msg.type == aiohttp.WSMsgType.TEXT:
                await _event(call, msg.data)
            else:
                break
    except (APIError, ConnectionError) as e:
        call.fail(e)
    finally:
        asyncio.get_running_loop().call_later(OUTCOME_TTL, ctx["calls"].pop, channel, None)
        if not ws.closed:
            await ws.close()
        await call.close("caller" if not call.finished.is_set() else "failed")
        log.info("call over: %s, replies %s", call.outcome.split(":")[0], call.latencies)
    return ws


async def _event(call: Call, raw: str) -> None:
    try:
        ev = json.loads(raw)
    except ValueError:
        return
    if ev.get("event") == "DTMF_END":
        await call.key(str(ev.get("digit", "")))


async def outcome(request: web.Request) -> web.Response:
    """Asterisk asks what to do once a call has left us. No answer, or
    "failed", plays the recorded message."""
    if not allowed(request):
        raise web.HTTPUnauthorized
    call = request.app[CTX]["calls"].get(request.match_info["channel"])
    return web.Response(text=call.outcome if call else "failed")


async def health(_: web.Request) -> web.Response:
    return web.json_response({"ok": True})


def build(api, stt, tts, vad) -> web.Application:
    app = web.Application()
    app[CTX] = {"api": api, "stt": stt, "tts": tts, "vad": vad, "calls": {}, "live": 0}
    app.add_routes([web.get("/media", media), web.get("/outcome/{channel}", outcome), web.get("/health", health)])
    return app


async def _app() -> web.Application:
    from app.speech import PocketTTS, SileroVAD, WhisperSTT

    if len(config.API_SECRET) < 32 or not config.PASSWORD:
        raise SystemExit("set RECEPTIONIST_VOICE_SECRET (32+ characters) and VOICE_PASSWORD")
    http = aiohttp.ClientSession()
    app = build(API(http), WhisperSTT(http), PocketTTS(), SileroVAD)
    SileroVAD()  # load once now, not during the first call

    async def close(_: web.Application) -> None:
        await http.close()

    app.on_cleanup.append(close)
    return app


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    # Speech libraries log what is being said.
    logging.getLogger("pocket_tts").setLevel(logging.WARNING)
    logging.getLogger("aiohttp.access").setLevel(logging.WARNING)
    web.run_app(_app(), host=config.HOST, port=config.PORT, print=None)
