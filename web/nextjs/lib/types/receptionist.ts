export interface Period {
  /** 1 is Monday. */
  day: number;
  open: string;
  close: string;
}

export interface SpecialDay {
  date: string;
  label: string;
  closed: boolean;
  open?: string;
  close?: string;
}

export type AlertKind = "message" | "urgent" | "transferred" | "unanswered" | "failed";

export interface Alerts {
  channels: string[];
  on: AlertKind[];
  details: boolean;
}

export interface Business {
  id: string;
  name: string;
  enabled: boolean;
  greeting: string;
  timezone: string;
  hours: Period[] | null;
  special_days: SpecialDay[] | null;
  emergency_info: string;
  voice: string;
  max_call_seconds: number;
  transcript_days: number;
  call_days: number;
  crm_website: string;
  alerts: Alerts;
  /** Greet a caller whose number is on file by their name. */
  greet_by_name: boolean;
}

export type EntryKind = "service" | "faq" | "fact";
export type PriceKind = "fixed" | "from" | "per_hour";

export interface EntryInput {
  kind: EntryKind;
  title: string;
  body: string;
  price_pence?: number;
  price_kind?: PriceKind;
  plus_vat?: boolean;
  offered: boolean;
  /** Only an approved entry is ever told to a caller. */
  approved: boolean;
}

export interface Entry extends EntryInput {
  id: string;
  approved_at?: string;
  updated_at: string;
}

export type QuoteItemKind = "count" | "extra" | "discount";

/** One question in a quote, and what its answer adds or takes off. */
export interface QuoteItem {
  kind: QuoteItemKind;
  label: string;
  ask: string;
  pence?: number;
  included?: number;
  most?: number;
  percent?: number;
}

export interface QuoteInput {
  title: string;
  base_pence: number;
  plus_vat: boolean;
  items: QuoteItem[];
  /** Only an approved quote is ever given to a caller. */
  approved: boolean;
}

export interface Quote extends QuoteInput {
  id: string;
  updated_at: string;
}

export interface PhoneNumber {
  id: string;
  number: string;
  label: string;
}

export interface TransferInput {
  label: string;
  number: string;
  /** Someone who answers in JobShout, instead of a number. */
  user_id?: string;
  always: boolean;
  position: number;
}

export interface Transfer extends TransferInput {
  id: string;
}

export interface Setup {
  checks: { key: string; done: boolean; without?: string }[];
  drafts: number;
  /** Every statement the receptionist may use, word for word. */
  knows: string[];
  greeting: string;
}

export type Outcome = "message" | "transferred" | "answered" | "unanswered" | "none" | "failed";

export interface Call {
  id: string;
  caller: string;
  dialled: string;
  status: "active" | "ended";
  started_at: string;
  duration_seconds: number;
  /** Absent until the call's record is written, shortly after it ends. */
  wrapped_at?: string;
  outcome: Outcome | "";
  urgent: boolean;
  transferred_to?: string;
  summary: string;
  questions: { text: string; answered: boolean }[] | null;
  lead_id?: string;
  transcript_deleted_at?: string;
}

export interface CallDetail {
  call: Call;
  turns: { turn: number; role: "caller" | "agent"; content: string; interrupted: boolean }[];
  messages: { id: string; caller_name: string; phone: string; body: string; confirmed: boolean }[];
  deliveries: {
    id: string;
    kind: "crm" | "alert";
    channel_id: string;
    status: "pending" | "done" | "failed";
    last_error?: string;
  }[];
}

export interface Lead {
  id: string;
  name: string;
  phone: string;
  email: string;
  status: "new" | "done";
  calls: number;
  crm: "none" | "pending" | "done" | "failed";
  crm_error?: string;
  last_at: string;
}

export interface AlertChannel {
  id: string;
  name: string;
  type: string;
  enabled: boolean;
}

export interface UsageRow {
  business_id: string;
  calls: number;
  minutes: number;
}
