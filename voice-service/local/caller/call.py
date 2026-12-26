"""A scripted caller: a small SIP phone that listens, speaks, interrupts and
presses keys, and times what it hears at its own end of the line.

    call.py NUMBER STEPS.json OUT

Steps: {"listen": 900}             wait until it has spoken, then been quiet this long (ms)
       {"say": "q1.ulaw"}          speak (8 kHz mu-law)
       {"interrupt": "stop.ulaw", "after": 1500}   speak this long after it starts talking
       {"key": "0"}   {"wait": 500}   {"mark": "name"}   {"hangup": true}
"""

import hashlib
import json
import os
import random
import re
import socket
import struct
import sys
import time

FRAME = 160
QUIET = b"\xff" * FRAME


def loud(data: bytes) -> bool:
    # In mu-law the low 7 bits fall as the level rises; below ~0x50 is speech.
    return sum((b & 0x7F) < 0x50 for b in data) > len(data) // 10


class Phone:
    def __init__(self, server: str, user: str, password: str) -> None:
        self.user, self.password = user, password
        self.addr = (socket.gethostbyname(server), 5060)
        self.sip = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.sip.connect(self.addr)
        self.ip = self.sip.getsockname()[0]
        self.rtp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.rtp.bind((self.ip, 0))
        self.rtp.setblocking(False)
        self.id = f"{random.getrandbits(64):x}@caller"
        self.tag, self.cseq, self.to = f"{random.getrandbits(32):x}", 0, ""
        self.seq, self.ts, self.ssrc = 0, 0, random.getrandbits(32)
        self.hung_up = False

    def _send(self, method: str, uri: str, body: str = "", extra: str = "", cseq: int | None = None) -> None:
        if cseq is None:
            self.cseq += 1
            cseq = self.cseq
        port = self.sip.getsockname()[1]
        head = (
            f"{method} {uri} SIP/2.0\r\nVia: SIP/2.0/UDP {self.ip}:{port};branch=z9hG4bK{random.getrandbits(48):x};rport\r\n"
            f"Max-Forwards: 70\r\nFrom: <sip:{self.user}@{self.addr[0]}>;tag={self.tag}\r\nTo: <{self.uri}>{self.to}\r\n"
            f"Call-ID: {self.id}\r\nCSeq: {cseq} {method}\r\nContact: <sip:{self.user}@{self.ip}:{port}>\r\n{extra}"
        )
        if body:
            head += "Content-Type: application/sdp\r\n"
        self.sip.send(f"{head}Content-Length: {len(body)}\r\n\r\n{body}".encode())

    def dial(self, number: str) -> None:
        self.uri = f"sip:{number}@{self.addr[0]}"
        port = self.rtp.getsockname()[1]
        sdp = (
            f"v=0\r\no=- 1 1 IN IP4 {self.ip}\r\ns=-\r\nc=IN IP4 {self.ip}\r\nt=0 0\r\nm=audio {port} RTP/AVP 0 101\r\n"
            "a=rtpmap:0 PCMU/8000\r\na=rtpmap:101 telephone-event/8000\r\na=fmtp:101 0-15\r\na=ptime:20\r\n"
        )
        self.sip.settimeout(10)
        self._send("INVITE", self.uri, sdp)
        while True:
            msg = self.sip.recv(65535).decode()
            code = int(msg.split()[1])
            if code < 200:
                continue
            tag = re.search(r"^To:.*?(;tag=[^\s;]+)", msg, re.M | re.I)
            self.to = tag[1] if tag else ""
            if code in (401, 407):
                self._send("ACK", self.uri, cseq=self.cseq)
                self.to = ""
                self._send("INVITE", self.uri, sdp, self._auth(msg))
                continue
            self._send("ACK", self.uri, cseq=self.cseq)
            if code != 200:
                raise SystemExit(f"call refused: {code}")
            self.media = (re.search(r"^c=IN IP4 (\S+)", msg, re.M)[1], int(re.search(r"^m=audio (\d+)", msg, re.M)[1]))
            self.sip.setblocking(False)
            return

    def _auth(self, msg: str) -> str:
        def md5(s: str) -> str:
            return hashlib.md5(s.encode()).hexdigest()

        head = re.search(r"^(WWW|Proxy)-Authenticate: Digest (.*)$", msg, re.M | re.I)
        f = dict(re.findall(r'(\w+)="?([^",\r]+)"?', head[2]))
        nc, cn = "00000001", f"{random.getrandbits(32):x}"
        ha1 = md5(f"{self.user}:{f['realm']}:{self.password}")
        res = md5(f"{ha1}:{f['nonce']}:{nc}:{cn}:auth:{md5('INVITE:' + self.uri)}")
        name = "Authorization" if head[1].upper() == "WWW" else "Proxy-Authorization"
        opaque = f', opaque="{f["opaque"]}"' if "opaque" in f else ""
        return (
            f'{name}: Digest username="{self.user}", realm="{f["realm"]}", nonce="{f["nonce"]}", uri="{self.uri}", '
            f'response="{res}", algorithm=MD5, qop=auth, nc={nc}, cnonce="{cn}"{opaque}\r\n'
        )

    def send(self, data: bytes, kind: int = 0, ts: int | None = None) -> None:
        self.seq = (self.seq + 1) & 0xFFFF
        self.rtp.sendto(struct.pack("!BBHII", 0x80, kind, self.seq, self.ts if ts is None else ts, self.ssrc) + data, self.media)

    def receive(self) -> bytes:
        out = b""
        while True:
            try:
                p = self.rtp.recv(2048)
            except BlockingIOError:
                break
            if p[1] & 0x7F == 0:
                out += p[12:]
        try:
            msg = self.sip.recv(65535).decode()
            if msg.startswith("BYE"):
                self.hung_up = True
                keep = "".join(m + "\r\n" for m in msg.split("\r\n") if re.match(r"(Via|From|To|Call-ID|CSeq):", m, re.I))
                self.sip.send(f"SIP/2.0 200 OK\r\n{keep}Content-Length: 0\r\n\r\n".encode())
        except BlockingIOError:
            pass
        return out

    def bye(self) -> None:
        if not self.hung_up:
            self._send("BYE", self.uri)


def run(number: str, steps: list[dict], audio: str, out: str) -> dict:
    ph = Phone(os.environ.get("SIP_SERVER", "asterisk"), "tester", os.environ["SIP_PASSWORD"])
    ph.dial(number)
    t0 = time.monotonic()
    heard, spoke = bytearray(), bytearray()
    log: list[dict] = []
    todo = list(steps)
    talk: list[bytes] = []
    last_loud = run_start = t0  # of what we hear
    hearing = False
    heard_since = False
    mine_ended = 0.0
    waiting_reply = cutting = 0.0
    label = ""
    entered = t0
    n = 0
    end_by = t0 + float(os.environ.get("CALL_LIMIT", "90"))
    while not ph.hung_up and time.monotonic() < end_by:
        # One 20 ms frame out, whatever came in.
        frame = talk.pop(0) if talk else QUIET
        ph.send(frame)
        ph.ts += FRAME
        spoke += frame
        now = time.monotonic()
        if loud(frame):
            mine_ended = now
        got = ph.receive()
        heard += got if got else QUIET
        if got and loud(got):
            if not hearing:
                hearing, run_start = True, now
                if waiting_reply and not talk and not cutting:
                    log.append({"step": label, "reply_ms": round((now - mine_ended) * 1000)})
                    waiting_reply = 0.0
            last_loud, heard_since = now, True
        elif hearing and now - last_loud > 0.35:
            hearing = False
            if cutting:
                log.append({"step": label, "stopped_after_ms": round((last_loud - cutting) * 1000)})
                cutting, waiting_reply, heard_since = 0.0, now, False
        if todo and not talk:
            s = todo[0]
            nxt = False
            if "listen" in s:
                nxt = heard_since and now - last_loud > s["listen"] / 1000
            elif "wait" in s:
                nxt = now - entered > s["wait"] / 1000
            elif "mark" in s:
                print(json.dumps({"mark": s["mark"], "at": round(now - t0, 2)}), flush=True)
                nxt = True
            elif "say" in s or ("interrupt" in s and hearing and now - run_start > s["after"] / 1000):
                name = s.get("say") or s["interrupt"]
                data = open(os.path.join(audio, name), "rb").read()
                talk = [data[i : i + FRAME].ljust(FRAME, b"\xff") for i in range(0, len(data), FRAME)]
                label, heard_since, waiting_reply = name, False, now
                if "interrupt" in s:
                    first = next(i for i, f in enumerate(talk) if loud(f))
                    cutting = now + first * 0.02
                nxt = True
            elif "key" in s:
                code = "0123456789*#".index(s["key"])
                for i in range(6):
                    ph.send(struct.pack("!BBH", code, (0x80 if i > 2 else 0) | 10, min(i + 1, 4) * FRAME), 101)
                label, heard_since, waiting_reply, mine_ended = "key " + s["key"], False, now, now
                nxt = True
            elif "hangup" in s:
                break
            if nxt:
                todo.pop(0)
                entered = now
        n += 1
        time.sleep(max(0.0, t0 + n * 0.02 - time.monotonic()))
    ph.bye()
    open(out + ".heard.ulaw", "wb").write(heard)
    open(out + ".spoke.ulaw", "wb").write(spoke)
    return {"events": log, "seconds": round(time.monotonic() - t0, 1), "they_hung_up": ph.hung_up, "steps_left": len(todo)}


if __name__ == "__main__":
    number, steps, out = sys.argv[1:4]
    res = run(number, json.load(open(steps)), "/audio", out)
    json.dump(res, open(out + ".json", "w"), indent=1)
    print(json.dumps(res), flush=True)
