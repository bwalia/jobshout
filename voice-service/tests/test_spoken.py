import threading

import numpy as np
import pytest

from app.speech import PocketTTS
from app.spoken import number, spoken


@pytest.mark.parametrize(
    ("figures", "words"),
    [
        ("£1,250", "one thousand two hundred and fifty pounds"),
        ("£1250", "one thousand two hundred and fifty pounds"),
        ("£65.50", "sixty-five pounds fifty"),
        ("£120", "one hundred and twenty pounds"),
        ("£150", "one hundred and fifty pounds"),
        ("£48", "forty-eight pounds"),
        ("£1", "one pound"),
        ("£0", "zero pounds"),
        ("£100", "one hundred pounds"),
        ("£65.00", "sixty-five pounds"),
        ("£65.05", "sixty-five pounds and five pence"),
        ("£1.01", "one pound and one penny"),
        ("£0.50", "fifty pence"),
        ("50p", "fifty pence"),
        ("1p", "one penny"),
        ("£1,005", "one thousand and five pounds"),
        ("£12,345.67", "twelve thousand three hundred and forty-five pounds sixty-seven"),
        ("£1,000,000", "one million pounds"),
        ("£20k", "twenty thousand pounds"),
        ("£1.5 million", "one million five hundred thousand pounds"),
        ("1,250 pounds", "one thousand two hundred and fifty pounds"),
        ("£65 pounds", "sixty-five pounds"),
        ("£50-£100", "fifty pounds to one hundred pounds"),
        ("£50–100", "fifty pounds to one hundred pounds"),
        ("€20", "twenty euros"),
        ("$9.99", "nine dollars ninety-nine"),
    ],
)
def test_amounts_are_written_as_words(figures, words):
    assert spoken(figures) == words
    # The full stop ends the sentence; it is not part of the amount.
    assert spoken(f"It is {figures}.") == f"It is {words}."


def test_the_rest_of_the_sentence_is_left_alone():
    assert spoken("A call-out costs £65 plus VAT, or £97.50 on Sundays.") == (
        "A call-out costs sixty-five pounds plus VAT, or ninety-seven pounds fifty on Sundays."
    )
    assert spoken("It is £30pp.") == "It is thirty pounds pp."


@pytest.mark.parametrize(
    "text",
    [
        "If you smell gas, call the National Gas Emergency Service on 0800 111 999.",
        "So that's Daniel Hart, on 0 7 7 0 0, 9 0 0, 1 2 3, and the message is: call me. Is that right?",
        "We are open Monday to Friday, 8 am to 5:30 pm.",
        "We close at 5p.m. on 24 December 2026.",
        "Please call NHS 111.",
        "It costs £1.255.",  # not an amount of money we can say
        "",
    ],
)
def test_other_figures_are_not_touched(text):
    assert spoken(text) == text


def test_numbers():
    assert [number(n) for n in (0, 19, 20, 21, 101, 999, 1000, 1100, 1_000_001)] == [
        "zero", "nineteen", "twenty", "twenty-one", "one hundred and one", "nine hundred and ninety-nine",
        "one thousand", "one thousand one hundred", "one million and one",
    ]  # fmt: skip


async def test_the_speech_engine_is_given_words():
    class Chunk:
        def numpy(self):
            return np.full(2400, 0.5, np.float32)

    class Model:
        given = []

        def generate_audio_stream(self, voice, text):
            self.given.append(text)
            yield Chunk()

    tts = PocketTTS.__new__(PocketTTS)  # without loading the real model
    tts.model, tts.lock, tts.voices = Model(), threading.Lock(), {"anna": object()}
    assert b"".join([c async for c in tts.stream("That is £1,250.", "anna")])
    assert tts.model.given == ["That is one thousand two hundred and fifty pounds."]
