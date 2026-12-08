/**
 * Money for the Usage dashboard. Costs are recorded in USD and GBP on every
 * AI call (converted at the rate of the day it was made), so switching the
 * currency picks the other stored figure rather than converting here.
 */

export type Currency = "GBP" | "USD";

export interface Money {
  usd: number | null;
  gbp: number | null;
}

const SYMBOL: Record<Currency, string> = { GBP: "£", USD: "$" };

/** The amount of m in the chosen currency; null when hidden or unknown. */
export function pick(m: Money | null | undefined, currency: Currency): number | null {
  if (!m) return null;
  const v = currency === "GBP" ? m.gbp : m.usd;
  return typeof v === "number" && Number.isFinite(v) ? v : null;
}

/**
 * £12.48 / $12.48 (never "US$", whatever the locale) for normal amounts, £0.0042 for tiny ones (up to 4 significant
 * digits after the leading zeros), £0.00 for nothing. "—" when the amount is
 * hidden or unknown.
 */
export function formatMoney(amount: number | null | undefined, currency: Currency): string {
  if (amount == null || !Number.isFinite(amount)) return "—";
  const abs = Math.abs(amount);
  if (abs === 0) return `${SYMBOL[currency]}0.00`;
  if (abs < 0.01) {
    const fmt = new Intl.NumberFormat("en-GB", {
      style: "currency",
      currency,
      currencyDisplay: "narrowSymbol",
      minimumSignificantDigits: 1,
      maximumSignificantDigits: 2,
    });
    // Two significant digits keeps "£0.0042" readable without a long tail.
    return fmt.format(amount);
  }
  return new Intl.NumberFormat("en-GB", {
    style: "currency",
    currency,
    currencyDisplay: "narrowSymbol",
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  }).format(amount);
}

/** formatMoney of the chosen currency's figure. */
export function formatPick(m: Money | null | undefined, currency: Currency): string {
  return formatMoney(pick(m, currency), currency);
}

/** Short axis label: £0, £0.50, £12, £1.2k. */
export function formatMoneyAxis(amount: number, currency: Currency): string {
  const s = SYMBOL[currency];
  if (amount === 0) return `${s}0`;
  if (Math.abs(amount) >= 1000) return `${s}${(amount / 1000).toFixed(1)}k`;
  if (Math.abs(amount) >= 10) return `${s}${amount.toFixed(0)}`;
  if (Math.abs(amount) >= 0.1) return `${s}${amount.toFixed(2)}`;
  return `${s}${amount.toPrecision(1)}`;
}

/** A USD unit price (per 1M tokens, per image) in the chosen currency. */
export function formatUnitPrice(usd: number | null | undefined, currency: Currency, fxUsdGbp: number): string {
  if (usd == null) return "—";
  const v = currency === "GBP" ? usd * fxUsdGbp : usd;
  if (v === 0) return `${SYMBOL[currency]}0`;
  if (Math.abs(v) < 0.01) return formatMoney(v, currency);
  return new Intl.NumberFormat("en-GB", { style: "currency", currency, currencyDisplay: "narrowSymbol", maximumFractionDigits: 4 }).format(v);
}
