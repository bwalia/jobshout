import numpy as np

from app.speech import WhisperSTT

SECOND = np.zeros(8000, np.int16)
HINT = "Workstation Shop. What is the price of a product? Dell, Lenovo."


class Heard(WhisperSTT):
    def __init__(self, hinted, plain):
        self.replies, self.asked = {HINT: hinted, "": plain}, []

    async def _ask(self, pcm, hint):
        self.asked.append(hint)
        return self.replies[hint]


async def test_a_hint_read_back_from_noise_is_not_believed():
    stt = Heard("What is the price of a product?", "")
    assert await stt.transcribe(SECOND, HINT) == "" and stt.asked == [HINT, ""]


async def test_a_real_question_that_matches_the_hint_is_kept():
    # and in the words the hint made clear, not those heard without it.
    asked = "What is the price of a product?"
    assert await Heard(asked, "What is the prize of a product?").transcribe(SECOND, HINT) == asked


async def test_other_words_are_heard_once():
    stt = Heard("Do you have Dell laptops?", "Do you have their laptops?")
    assert await stt.transcribe(SECOND, HINT) == "Do you have Dell laptops?" and stt.asked == [HINT]


async def test_enough_voice_is_not_listened_to_twice():
    stt = Heard("What is the price of a product?", "")
    assert await stt.transcribe(SECOND, HINT, voiced=1.4) and stt.asked == [HINT]
    stt = Heard("What is the price of a product?", "")
    assert await stt.transcribe(SECOND, HINT, voiced=0.3) == "" and stt.asked == [HINT, ""]
