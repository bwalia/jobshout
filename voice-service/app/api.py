"""The JobShout API: it knows the business and decides what is said."""

import json
import time
from collections.abc import AsyncIterator

import aiohttp
import jwt

from app import config


class APIError(Exception):
    pass


class API:
    def __init__(self, http: aiohttp.ClientSession, url: str = config.API_URL, secret: str = config.API_SECRET) -> None:
        self.http, self.url, self.secret = http, url.rstrip("/"), secret

    async def start(self, dialled: str, caller: str, channel: str) -> dict:
        now = int(time.time())
        token = jwt.encode({"aud": "receptionist-voice", "iat": now, "exp": now + 60}, self.secret, algorithm="HS256")
        return await self._post("/calls", token, {"dialled": dialled, "caller": caller, "channel_id": channel})

    async def _post(self, path: str, token: str, body: dict) -> dict:
        try:
            async with self.http.post(self.url + path, json=body, headers=_auth(token), timeout=aiohttp.ClientTimeout(total=5)) as r:
                if r.status >= 300:
                    raise APIError(f"{path}: {r.status}")
                return await r.json()
        except (aiohttp.ClientError, TimeoutError) as e:
            raise APIError(f"{path}: {type(e).__name__}") from e

    async def turn(self, token: str, turn: int, text: str = "", key: str = "") -> AsyncIterator[dict]:
        """Streams what to do next. Leaving the loop stops the model."""
        done = False
        try:
            async with self.http.post(
                self.url + "/turn", json={"turn": turn, "text": text, "key": key}, headers=_auth(token),
                timeout=aiohttp.ClientTimeout(total=30, sock_read=12),
            ) as r:
                if r.status != 200:
                    raise APIError(f"/turn: {r.status}")
                async for line in r.content:
                    ev = json.loads(line)
                    if ev["type"] == "error":
                        raise APIError("/turn: failed part way")
                    done = done or ev["type"] == "done"
                    yield ev
        except (aiohttp.ClientError, TimeoutError, ValueError) as e:
            raise APIError(f"/turn: {type(e).__name__}") from e
        if not done:
            raise APIError("/turn: cut short")

    async def note(self, token: str, **body) -> None:
        await self._post("/note", token, body)

    async def end(self, token: str, reason: str) -> None:
        await self._post("/end", token, {"reason": reason})


def _auth(token: str) -> dict:
    return {"Authorization": "Bearer " + token}
