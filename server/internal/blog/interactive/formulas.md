<!-- A copy of bwalia/opsapi skills/opsapi-interactive-content/references/formulas.md (OpsAPI 1.0.563). The Article
     Writer designs blocks by it (internal/blog/tool.go): when the skill changes,
     copy it here again, and keep block_rules.go's checks in step with it. -->

# Formulas

A `calculation` field's `formula` is a small, safe expression. The same engine runs in the reader's browser (live,
as they move a slider) and on the server (`test_form`, every send, rate alerts), so a formula that passes
`test_form` shows the reader exactly those numbers.

## What a formula can use

- **Numbers:** `12`, `5.64`, `-0.25`. No `1,000`, no `£`, no `%`: write `1000` and `5.64`.
- **Text** in double or single quotes, to compare with a choice: `fix == "5"`.
- **`true` and `false`.**
- **Keys of fields above it:** a `number` or `rating` is a number; a `radio`/`single_select` is its option's
  **value** as text; a `boolean` is `true`/`false`; a `calculation` is whatever it worked out. Personal fields
  (email, name, text…) can't be used.

## Operators

| | |
|---|---|
| `+ - * /` | arithmetic. `/` by zero gives no value |
| `%` | remainder (floored) |
| `^` | power, right to left: `2^3^2` = `2^9`; `-2^2` = `-4` |
| `== != < <= > >=` | compare two values; one comparison at a time (`a < b and b < c`, never `a < b < c`) |
| `and or not` | yes/no logic |
| `( )` | grouping |

`==` never converts: `"5" == 5` is false. A choice's value is text, so compare it with text (`fix == "5"`) or
turn it into a number with `number(fix)`.

## Functions

| function | gives |
|---|---|
| `if(condition, a, b)` | `a` when the condition is true, `b` when false. Only the branch taken is worked out |
| `min(a, b, …)`, `max(a, b, …)` | the smallest / largest of up to 20 numbers |
| `round(x)`, `round(x, d)` | rounded half away from zero to `d` decimals (default 0; `d` may be negative: `round(x, -3)` = nearest thousand) |
| `floor(x)`, `ceil(x)`, `abs(x)` | |
| `sqrt(x)` | no value for a negative `x` |
| `clamp(x, lo, hi)` | `x` kept between `lo` and `hi` |
| `number(v)` | a choice value like `"125"` or `"-0.25"` as a number; `true`/`false` as 1/0 |
| `pmt(rate, n, pv)` | the payment per period of a loan: `rate` per period as a fraction, `n` periods, `pv` borrowed. A £200,000 25-year repayment mortgage at 5%: `pmt(5 / 100 / 12, 25 * 12, 200000)` = 1169.18 a month |

## Missing values

When an input is empty or out of range, a division is by zero, or a result isn't a finite number, the
calculation has **no value**. It shows as "—", and every calculation that uses it has no value too. That's on
purpose: a tool never shows a number built on a bad input. `and`, `or` and `if` follow three-valued logic:
`false and (no value)` is `false`, `true or (no value)` is `true`, and `if` with no condition gives no value.

## Limits

At most 1000 characters, 500 parts and 40 levels of brackets. If you reach one, split the formula into several
calculations; named steps (`stress`, `max_loan`, `shortfall`) are easier to test and to read anyway.

## Formatting

`format` controls how a calculation is shown (in the tool, results, bars, emails):

| style | en example | notes |
|---|---|---|
| `number` | `1,234.57` | default 2 decimals |
| `currency` | `£119,372` | `currency`: GBP (default), EUR, USD, AUD, CAD, NZD, INR, JPY show a symbol; any other 3-letter code shows the code. Default 0 decimals |
| `percent` | `5.64%` | the value as it is (5.64 → 5.64%); default 2 decimals |

Negative money shows as `-£25`. The form's `language` sets separators and where the symbol goes
(`de`: `119.372 £`; `nl`: `£ 119.372`). Rounding for display never changes the value later formulas use.

## Patterns

```text
Constant (hidden):          5.64
Choice to number:           number(tax) / 100
Pick by choice:             if(fix == "5", 6.04, 5.64)
Floor and stress:           if(fix == "5", max(rate + 1, 5.5), max(rate + 2, 5.5))
Monthly from yearly:        salary / 12
Capped at a limit:          min(loan, max_loan, price * ltv / 100)
Never below zero:           max(0, income - allowance)
A band (tax-style):         min(max(income - 12570, 0), 50270 - 12570) * 0.2
Yes/no for logic:           shortfall > 0
Size without the sign:      abs(interest_change)
```

## Testing a formula

`test_form` runs the server's engine on your cases; nothing is saved. Work out each expected value from your
source independently (by hand or from the source's own example), never by copying what the form gives. Check at
least: the source's worked example, an edge (a floor, a cap, zero), and a case where a different branch of an
`if` or a different result sentence applies.
