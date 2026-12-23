import numpy as np

from app import audio


def test_ulaw_matches_the_standard():
    # Known G.711 values: silence, and the two extremes.
    assert audio.pcm_to_ulaw(np.array([0], np.int16)) == b"\xff"
    assert list(audio.ulaw_to_pcm(b"\xff\x00\x80")) == [0, -32124, 32124]


def test_ulaw_round_trip():
    codes = bytes(c for c in range(256) if c != 0x7F)  # 0x7f is minus zero
    assert audio.pcm_to_ulaw(audio.ulaw_to_pcm(codes)) == codes


def test_downsampler_is_seamless_across_chunks():
    t = np.arange(24000) / 24000
    x = (0.5 * np.sin(2 * np.pi * 440 * t)).astype(np.float32)
    whole = audio.Downsampler().feed(x)
    d = audio.Downsampler()
    parts = b"".join(d.feed(x[i : i + 777]) for i in range(0, len(x), 777))
    assert parts == whole
    assert abs(len(whole) - 8000) <= 1


def test_leading_silence_is_trimmed_without_clipping():
    t = audio.TrimStart()
    tone = audio.pcm_to_ulaw(np.full(400, 5000, np.int16))
    assert t.feed(b"\xff" * 3000) == b""
    out = t.feed(b"\xff" * 100 + tone)
    assert out == b"\xff" * 240 + tone
    assert t.feed(b"\xff" * 50) == b"\xff" * 50
