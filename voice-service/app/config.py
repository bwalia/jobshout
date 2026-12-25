"""Settings, all from the environment."""

import os


def _ms(name: str, default: int) -> float:
    return int(os.environ.get(name, default)) / 1000


API_URL = os.environ.get("RECEPTIONIST_API_URL", "http://127.0.0.1:8181/api/v1/receptionist-voice")
# Shared with the JobShout API (RECEPTIONIST_VOICE_SECRET there).
API_SECRET = os.environ.get("RECEPTIONIST_VOICE_SECRET", "")

HOST = os.environ.get("VOICE_HOST", "127.0.0.1")
PORT = int(os.environ.get("VOICE_PORT", "8775"))
# What Asterisk logs in with.
USER = os.environ.get("VOICE_USER", "asterisk")
PASSWORD = os.environ.get("VOICE_PASSWORD", "")

STT_URL = os.environ.get("STT_URL", "http://127.0.0.1:8178/inference")
TTS_VOICE = os.environ.get("TTS_VOICE", "anna")
# Every voice a business may pick. They are fetched when the service starts,
# never during a call; one that is not here falls back to TTS_VOICE.
TTS_VOICES = [v for v in os.environ.get("TTS_VOICES", "anna,charles").split(",") if v]
TTS_THREADS = int(os.environ.get("TTS_THREADS", "4"))

# Calls beyond this get the recorded message rather than a slow receptionist.
MAX_CALLS = int(os.environ.get("VOICE_MAX_CALLS", "2"))

# How long a caller must be quiet before they have finished. Transcribing
# starts earlier and is thrown away if they carry on.
END_SILENCE = _ms("VOICE_END_SILENCE_MS", 900)
# The same while they read out a phone number or a message.
END_SILENCE_LONG = _ms("VOICE_END_SILENCE_LONG_MS", 1100)
EARLY_STT = _ms("VOICE_EARLY_STT_MS", 250)
# Also start on the answer then. It is only spoken once they have finished.
THINK_EARLY = os.environ.get("VOICE_THINK_EARLY", "1") == "1"
# How much speech stops the receptionist talking: more than a cough or an "mm".
BARGE_IN = _ms("VOICE_BARGE_IN_MS", 450)
# The same while it is only thinking, when there is nothing to cut off.
CARRY_ON = _ms("VOICE_CARRY_ON_MS", 200)
# Quiet from the caller before "are you still there?", and again before goodbye.
IDLE = _ms("VOICE_IDLE_MS", 9000)
