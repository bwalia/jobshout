/**
 * Ask AI hand-off and memory: the last model picked (kept across visits), the
 * question waiting to be sent when Chat opens, the model a chat session was
 * switched to, and whether the access pop-up was already shown this session.
 */

export interface ChosenModel {
  provider: string;
  model: string;
}

export interface PendingAsk extends ChosenModel {
  content: string;
}

const LAST_MODEL = "jobshout.askAi.lastModel";
const PENDING = "jobshout.askAi.pending";
const DRAFT = "jobshout.askAi.draft";
const POPUP_SHOWN = "jobshout.askAi.accessPopupShown";
const SESSION_MODEL = "jobshout.chat.model.";
const CHAT_DRAFT = "jobshout.chat.draft";

function read<T>(store: Storage | undefined, key: string): T | null {
  if (!store) return null;
  try {
    const raw = store.getItem(key);
    return raw ? (JSON.parse(raw) as T) : null;
  } catch {
    return null;
  }
}

function write(store: Storage | undefined, key: string, value: unknown): void {
  if (!store) return;
  try {
    if (value === null) store.removeItem(key);
    else store.setItem(key, JSON.stringify(value));
  } catch {
    /* storage full or blocked: memory only */
  }
}

const local = () => (typeof window === "undefined" ? undefined : window.localStorage);
const session = () => (typeof window === "undefined" ? undefined : window.sessionStorage);

export const lastModel = {
  get: () => read<ChosenModel>(local(), LAST_MODEL),
  set: (m: ChosenModel | null) => write(local(), LAST_MODEL, m),
};

/** The typed question, kept if the user leaves for checkout and comes back. */
export const askDraft = {
  get: () => read<PendingAsk>(session(), DRAFT),
  set: (d: PendingAsk | null) => write(session(), DRAFT, d),
};

/** The chat message being typed, kept across a trip to subscribe. Read once. */
export const chatDraft = {
  set: (text: string) => write(session(), CHAT_DRAFT, text || null),
  take: (): string | null => {
    const t = read<string>(session(), CHAT_DRAFT);
    write(session(), CHAT_DRAFT, null);
    return t;
  },
};

/** The question Chat sends as soon as it opens. Read once. */
export const pendingAsk = {
  set: (p: PendingAsk) => write(session(), PENDING, p),
  take: (): PendingAsk | null => {
    const p = read<PendingAsk>(session(), PENDING);
    write(session(), PENDING, null);
    return p;
  },
};

/** The model a chat session answers on, when one was chosen. */
export const sessionModel = {
  get: (sessionId: string) => read<ChosenModel>(session(), SESSION_MODEL + sessionId),
  set: (sessionId: string, m: ChosenModel | null) => write(session(), SESSION_MODEL + sessionId, m),
};

/** The access pop-up appears at most once per browser session. */
export const accessPopup = {
  shown: () => read<boolean>(session(), POPUP_SHOWN) === true,
  markShown: () => write(session(), POPUP_SHOWN, true),
};

/** Usage level of a meter: warnings at 80% and 95%. */
export function usageLevel(used: number, limit: number): "ok" | "warn" | "critical" | "full" {
  if (limit <= 0) return "ok";
  const pct = used / limit;
  if (pct >= 1) return "full";
  if (pct >= 0.95) return "critical";
  if (pct >= 0.8) return "warn";
  return "ok";
}

/** The plan allowance a model counts against (most specific wins, as on the server). */
export function meterFor<M extends { kind: string; provider: string; model: string }>(
  meters: M[],
  kind: string,
  provider: string,
  model: string
): M | undefined {
  const glob = (pat: string, s: string) =>
    new RegExp("^" + pat.toLowerCase().replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*").replace(/\?/g, ".") + "$").test(
      s.toLowerCase()
    );
  let best: M | undefined;
  let bestScore = -1;
  for (const m of meters) {
    if (m.kind !== kind) continue;
    let score = 0;
    if (m.provider === provider) score = 1000;
    else if (m.provider !== "*") continue;
    if (m.model === model) score += 500;
    else if (m.model !== "*") {
      if (!glob(m.model, model)) continue;
      score += 1 + m.model.length;
    }
    if (score > bestScore) {
      best = m;
      bestScore = score;
    }
  }
  return best;
}
