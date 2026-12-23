from tokenizers import Tokenizer, models


def test_the_speech_engine_can_use_the_installed_tokenizers():
    # Pocket TTS calls this while loading. tokenizers 1.0 dropped it, and the
    # service then died at start-up on every fresh install.
    assert Tokenizer(models.WordLevel({"a": 0}, unk_token="a")).get_vocab_size() == 1
