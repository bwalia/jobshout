"""Hears when the caller starts and stops speaking."""

from collections import deque

import numpy as np

from app import audio, config

START, BARGE, PAUSE, RESUME, END = "start", "barge", "pause", "resume", "end"


class TurnDetector:
    """Feeds on phone audio and returns events.

    start  - the caller may be speaking
    barge  - they certainly are: stop talking over them
    pause  - quiet long enough to be worth transcribing already
    resume - they carried on after all
    end    - they have finished
    """

    WINDOW = 256
    SECONDS = WINDOW / audio.RATE
    LONGEST = 60  # then the first gap between words ends the turn

    def __init__(self, vad) -> None:
        self.vad = vad
        self.buf = np.zeros(0, np.int16)
        self.pre: deque[np.ndarray] = deque(maxlen=10)  # 320 ms before speech
        self.speech: list[np.ndarray] = []
        self.active = self.barged = self.paused = False
        self.voiced = self.quiet = self.voiced_last = 0.0
        self.end_silence = config.END_SILENCE
        self.barge_in = config.BARGE_IN

    def feed(self, pcm: np.ndarray) -> list[str]:
        out: list[str] = []
        self.buf = np.concatenate([self.buf, pcm])
        while len(self.buf) >= self.WINDOW:
            win, self.buf = self.buf[: self.WINDOW], self.buf[self.WINDOW :]
            out += self._window(win)
        return out

    def _window(self, win: np.ndarray) -> list[str]:
        p = self.vad(win)
        talking = p > (0.35 if self.active else 0.5)
        if not self.active:
            self.pre.append(win)
            if not talking:
                self.voiced = 0.0
                return []
            self.voiced += self.SECONDS
            if self.voiced < 2 * self.SECONDS:
                return []
            self.active, self.barged, self.paused, self.quiet = True, False, False, 0.0
            self.speech = list(self.pre)
            self.pre.clear()
            return [START]
        self.speech.append(win)
        out: list[str] = []
        if talking:
            self.voiced += self.SECONDS
            self.quiet = 0.0
            if self.paused:
                self.paused = False
                out.append(RESUME)
            if not self.barged and self.voiced >= self.barge_in:
                self.barged = True
                out.append(BARGE)
            return out
        self.quiet += self.SECONDS
        if not self.paused and self.quiet >= config.EARLY_STT:
            self.paused = True
            out.append(PAUSE)
        if self.quiet >= self.end_silence or len(self.speech) * self.SECONDS > self.LONGEST:
            self.active, self.voiced_last, self.voiced = False, self.voiced, 0.0
            out.append(END)
        return out

    def audio(self) -> np.ndarray:
        """The caller's words so far, ending shortly after they stopped."""
        pcm = np.concatenate(self.speech) if self.speech else np.zeros(0, np.int16)
        cut = int(max(0.0, self.quiet - 0.2) * audio.RATE)
        return pcm[: len(pcm) - cut] if cut else pcm
