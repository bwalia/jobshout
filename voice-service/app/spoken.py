"""Writes amounts of money as words.

The speech engine misreads figures: "£1,250" came out as "one thousand" and
"£65.50" lost its pence. The words come out right. Only the engine is given
them; the transcript keeps the figures.
"""

import re
from decimal import Decimal

_ONES = (
    "zero one two three four five six seven eight nine ten eleven twelve thirteen "
    "fourteen fifteen sixteen seventeen eighteen nineteen"
).split()
_TENS = "_ _ twenty thirty forty fifty sixty seventy eighty ninety".split()
_BIG = ((10**9, "billion"), (10**6, "million"), (1000, "thousand"))
_TIMES = {"k": 10**3, "thousand": 10**3, "m": 10**6, "million": 10**6, "bn": 10**9, "billion": 10**9}

# One, many, and the same for the hundredth part.
_MONEY = {
    "£": ("pound", "pounds", "penny", "pence"),
    "€": ("euro", "euros", "cent", "cents"),
    "$": ("dollar", "dollars", "cent", "cents"),
}
_SIGN = {many: sign for sign, (_, many, _, _) in _MONEY.items()}

_NUMBER = r"((?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?)((?:k|m|bn| ?(?:thousand|million|billion))\b)?"
# "£50-100", then "£65" (and "£65 pounds"), then "65 pounds", then "50p".
_RANGE = re.compile(rf"([£€$]) ?{_NUMBER}[-–—]{_NUMBER}(?![0-9,.]*[0-9])", re.I)
_SIGNED = re.compile(rf"([£€$]) ?{_NUMBER}(?: (?:pounds|euros|dollars)\b)?", re.I)
_NAMED = re.compile(rf"(?<![0-9.,]){_NUMBER} (pounds|euros|dollars)\b", re.I)
_PENCE = re.compile(r"(?<![0-9.,])([0-9]{1,3})(?:p\b(?!\.m)| pence\b)", re.I)
_TO = re.compile(r"(?<=[0-9kmn]) ?[-–—] ?(?=[£€$] ?[0-9])", re.I)


def number(n: int) -> str:
    """A whole number below a million million, in British English."""
    if n < 20:
        return _ONES[n]
    if n < 100:
        return _TENS[n // 10] + (f"-{_ONES[n % 10]}" if n % 10 else "")
    if n < 1000:
        return f"{_ONES[n // 100]} hundred" + (f" and {number(n % 100)}" if n % 100 else "")
    for size, name in _BIG:
        if n >= size:
            rest = n % size
            link = " and " if rest < 100 else " "
            return f"{number(n // size)} {name}" + (link + number(rest) if rest else "")
    raise AssertionError("unreachable")


def _amount(sign: str, figures: str, times: str | None) -> str | None:
    """The amount in words, or None for one we cannot say exactly."""
    value = Decimal(figures.replace(",", "")) * (_TIMES[times.strip().lower()] if times else 1)
    small = value * 100
    if small != int(small) or value >= 10**12:
        return None
    whole, part = divmod(int(small), 100)
    one, many, one_part, many_parts = _MONEY[sign]
    parts = f"{number(part)} {one_part if part == 1 else many_parts}"
    if part and not whole:
        return parts
    said = f"{number(whole)} {one if whole == 1 else many}"
    if not part:
        return said
    # "sixty-five pounds fifty", but "sixty-five pounds and five pence".
    return f"{said} and {parts}" if part < 10 else f"{said} {number(part)}"


def _join(m: re.Match, said: str | None) -> str:
    if said is None:
        return m[0]
    # "£65pp" must not run into the word.
    return said + " " if m.string[m.end() : m.end() + 1].isalnum() else said


def _range(m: re.Match) -> str:
    sign, low, low_times, high, high_times = m.groups()
    a, b = _amount(sign, low, low_times or high_times), _amount(sign, high, high_times)
    return _join(m, f"{a} to {b}" if a and b else None)


def spoken(text: str) -> str:
    """text as the speech engine should be given it."""
    text = _TO.sub(" to ", text)
    text = _RANGE.sub(_range, text)
    text = _SIGNED.sub(lambda m: _join(m, _amount(m[1], m[2], m[3])), text)
    text = _NAMED.sub(lambda m: _join(m, _amount(_SIGN[m[3].lower()], m[1], m[2])), text)
    return _PENCE.sub(lambda m: f"{number(int(m[1]))} {'penny' if m[1] == '1' else 'pence'}", text)
