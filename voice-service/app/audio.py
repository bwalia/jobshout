"""Phone audio: 8 kHz mu-law on the wire, 16-bit PCM inside."""

import io
import wave

import numpy as np

RATE = 8000


def _decode_table() -> np.ndarray:
    u = ~np.arange(256, dtype=np.uint8)
    exp, mant = (u >> 4) & 7, (u & 15).astype(np.int32)
    mag = (((mant << 3) + 132) << exp.astype(np.int32)) - 132
    return np.where(u & 128, -mag, mag).astype(np.int16)


_DECODE = _decode_table()


def _encode_table() -> np.ndarray:
    # Nearest mu-law code for every 16-bit value.
    order = np.argsort(_DECODE, kind="stable")
    levels = _DECODE[order].astype(np.int32)
    x = np.arange(-32768, 32768)
    hi = np.clip(np.searchsorted(levels, x), 1, 255)
    pick = np.where(x - levels[hi - 1] <= levels[hi] - x, hi - 1, hi)
    codes = order[pick].astype(np.uint8)
    codes[codes == 0x7F] = 0xFF  # zero has two codes; 0xff is the usual one
    return codes


_ENCODE = _encode_table()


def ulaw_to_pcm(data: bytes) -> np.ndarray:
    return _DECODE[np.frombuffer(data, dtype=np.uint8)]


def pcm_to_ulaw(pcm: np.ndarray) -> bytes:
    return _ENCODE[pcm.astype(np.int32) + 32768].tobytes()


def wav(pcm: np.ndarray, rate: int = RATE) -> bytes:
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(pcm.astype("<i2").tobytes())
    return buf.getvalue()


class TrimStart:
    """Drops the silence before the first sound, which a caller would hear as
    a slow reply."""

    KEEP = 240  # 30 ms, so the first sound is not clipped
    LEVEL = 250

    def __init__(self) -> None:
        self.held: bytes | None = b""

    def feed(self, data: bytes) -> bytes:
        if self.held is None:
            return data
        self.held += data
        sound = np.nonzero(np.abs(ulaw_to_pcm(self.held).astype(np.int32)) > self.LEVEL)[0]
        if not len(sound):
            return b""
        out, self.held = self.held[max(0, int(sound[0]) - self.KEEP) :], None
        return out


class Downsampler:
    """Turns a stream of 24 kHz float audio into 8 kHz mu-law."""

    FACTOR = 3

    def __init__(self) -> None:
        n = np.arange(-31, 32)
        taps = np.sinc(n * (2 * 3500 / 24000)) * np.hamming(63)
        self.taps = (taps / taps.sum()).astype(np.float32)
        self.tail = np.zeros(62, np.float32)
        self.phase = 0

    def feed(self, x: np.ndarray) -> bytes:
        buf = np.concatenate([self.tail, x.astype(np.float32).reshape(-1)])
        if len(buf) < 63:
            self.tail = buf
            return b""
        y = np.convolve(buf, self.taps, "valid")
        out = y[self.phase :: self.FACTOR]
        self.phase = (self.phase - len(y)) % self.FACTOR
        self.tail = buf[-62:]
        return pcm_to_ulaw(np.clip(out * 32767, -32768, 32767))
