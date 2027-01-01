import type { EntryInput, EntryKind, PriceKind } from "@/lib/types/receptionist";

/** The server's limit on everything entered for a business (maxKnowledge). */
export const MAX_KNOWLEDGE = 6000;
const MAX_TITLE = 160;
const MAX_FILE = 200_000;

export const TEMPLATE = [
  "kind,title,details,price,price_kind,plus_vat,offered",
  'faq,Are you open on Saturday?,"Yes, from 10am to 2pm.",,,,',
  "service,Call-out,This includes the first half hour.,65,fixed,yes,yes",
  "service,New boilers,,,,,no",
  'fact,Areas covered,"We cover Leeds, Bradford and Wakefield.",,,,',
].join("\r\n");

export interface Parsed {
  entries: EntryInput[];
  /** Rows left out, and why. Row 1 is the headings. */
  problems: string[];
}

/** Splits CSV into rows: quoted cells may hold commas, line breaks and "". */
function split(text: string, comma: string): { row: number; cells: string[] }[] {
  const rows: { row: number; cells: string[] }[] = [];
  let cells: string[] = [];
  let cell = "";
  let quoted = false;
  const endRow = () => {
    cells.push(cell);
    rows.push({ row: rows.length + 1, cells });
    cells = [];
    cell = "";
  };
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c !== '"') cell += c;
      else if (text[i + 1] === '"') cell += text[++i];
      else quoted = false;
    } else if (c === '"' && !cell.trim()) {
      cell = "";
      quoted = true;
    } else if (c === comma) {
      cells.push(cell);
      cell = "";
    } else if (c === "\n") endRow();
    else if (c !== "\r") cell += c;
  }
  if (quoted) throw new Error('A quote mark (") is opened but never closed.');
  if (cell || cells.length) endRow();
  return rows.filter((r) => r.cells.some((x) => x.trim()));
}

const HEADINGS: Record<string, string> = {
  kind: "kind", type: "kind",
  title: "title", question: "title", name: "title", service: "title", topic: "title",
  details: "body", answer: "body", body: "body", description: "body",
  price: "price", price_kind: "price_kind", plus_vat: "plus_vat", offered: "offered",
};
const PRICE_KINDS: Record<string, PriceKind> = { "": "fixed", fixed: "fixed", from: "from", per_hour: "per_hour" };
const word = (s: string) => s.trim().toLowerCase().replace(/[\s-]+/g, "_");
const tidy = (s: string) => s.trim().replace(/\s+/g, " ");
const bytes = (s: string) => new TextEncoder().encode(s).length;

function yes(s: string, blank: boolean, column: string): boolean {
  const v = word(s);
  if (!v) return blank;
  if (["yes", "y", "true", "1"].includes(v)) return true;
  if (["no", "n", "false", "0"].includes(v)) return false;
  throw new Error(`${column} must be yes or no`);
}

function toEntry(get: (column: string) => string, fallback?: EntryKind): EntryInput {
  const kind = (word(get("kind")) || fallback) as EntryKind;
  if (!["service", "faq", "fact"].includes(kind)) throw new Error("kind must be service, faq or fact");
  const title = tidy(get("title"));
  const body = tidy(get("body"));
  if (kind !== "fact" && !title) throw new Error(kind === "faq" ? "the question is missing" : "the service name is missing");
  if (kind !== "service" && !body) throw new Error(kind === "faq" ? "the answer is missing" : "the details are missing");
  if (bytes(title) > MAX_TITLE) throw new Error(`the title is over ${MAX_TITLE} characters`);
  // Always a draft: a slip in the file must not reach a caller unread.
  const entry: EntryInput = { kind, title, body, offered: true, approved: false };
  const price = get("price").trim();
  if (kind !== "service") {
    if (price) throw new Error("only a service has a price");
    return entry;
  }
  entry.offered = yes(get("offered"), true, "offered");
  if (!price) return entry;
  if (!entry.offered) throw new Error("a service you do not offer cannot have a price");
  const pounds = price.replace(/^£\s*/, "");
  if (!/^(\d+|\d{1,3}(,\d{3})+)(\.\d{1,2})?$/.test(pounds)) throw new Error(`the price "${price}" must be a number, like 85 or 85.50`);
  const price_kind = PRICE_KINDS[word(get("price_kind"))];
  if (!price_kind) throw new Error("price_kind must be fixed, from or per_hour");
  return { ...entry, price_pence: Math.round(Number(pounds.replace(/,/g, "")) * 100), price_kind, plus_vat: yes(get("plus_vat"), false, "plus_vat") };
}

/** Reads services, FAQs and facts from CSV text. Throws when no row can be. */
export function parseEntries(text: string): Parsed {
  const clean = text.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const first = clean.split("\n", 1)[0];
  // Excel writes semicolons where the comma is the decimal mark.
  const [head, ...rows] = split(clean, !first.includes(",") && first.includes(";") ? ";" : ",");
  if (!head) throw new Error("The file is empty.");
  const names = head.cells.map(word);
  const columns = names.map((h) => HEADINGS[h]);
  if (!columns.includes("title") && !columns.includes("body"))
    throw new Error("The first row must be headings, such as kind, title, details. Download the example to see them.");
  const fallback = names.includes("question") ? "faq" : undefined;
  const out: Parsed = { entries: [], problems: [] };
  for (const { row, cells } of rows) {
    try {
      out.entries.push(toEntry((c) => cells[columns.indexOf(c)] ?? "", fallback));
    } catch (e) {
      out.problems.push(`Row ${row}: ${(e as Error).message}.`);
    }
  }
  return out;
}

/** A CSV file's text. Excel on Windows still saves £ outside UTF-8. */
export async function readCsv(file: File): Promise<string> {
  if (file.size > MAX_FILE) throw new Error("That file is too big for a list of services and FAQs.");
  const data = await file.arrayBuffer();
  if (new Uint8Array(data.slice(0, 2)).join() === "80,75") throw new Error("That is an Excel file. In Excel choose Save As, then CSV.");
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(data);
  } catch {
    return new TextDecoder("windows-1252").decode(data);
  }
}

const sameKey = (e: EntryInput) => `${e.kind}|${tidy(e.title || e.body).toLowerCase()}`;

/** The entries not already there, each once. */
export function onlyNew(entries: EntryInput[], existing: EntryInput[]): EntryInput[] {
  const seen = new Set(existing.map(sameKey));
  return entries.filter((e) => !seen.has(sameKey(e)) && seen.add(sameKey(e)));
}

export const size = (entries: EntryInput[]) => entries.reduce((n, e) => n + bytes(e.title) + bytes(e.body), 0);
