/**
 * Pure helpers behind the Insights sidebar and archive: week/month grouping,
 * related-post scoring and the article's table of contents. No I/O, so they
 * run the same on the server and in tests.
 *
 * Dates are grouped in UTC and weeks start on Monday, everywhere — the
 * sidebar counts, the archive URLs and the archive filters all agree.
 */

export const ARCHIVE_BASE = "/insights/archive";

export type ArchiveTopic = { slug: string; name: string };

/** One published item, as much as the archive and sidebar need. */
export type ArchivePost = {
  slug: string;
  title: string;
  kind: string;
  summary: string;
  topics: ArchiveTopic[];
  /** ISO-8601. Items without a publication date never reach the archive. */
  published_at: string;
  updated_at?: string;
};

export type ArchiveMonth = { month: number; count: number };
export type ArchiveYear = { year: number; count: number; months: ArchiveMonth[] };

export type ArchiveTree = {
  thisWeek: { start: string; count: number };
  thisMonth: { year: number; month: number; count: number };
  years: ArchiveYear[];
};

export type ArchiveWeek = { start: string; count: number };

export type ArchiveFilter = { year?: number; month?: number; week?: string };

export type TocItem = { id: string; text: string; level: 2 | 3 };

/* --- Dates ---------------------------------------------------------------- */

function toDate(value: string | Date): Date {
  return value instanceof Date ? value : new Date(value);
}

/** Midnight UTC on the Monday of the week containing `date`. */
export function weekStart(date: string | Date): Date {
  const d = toDate(date);
  const day = d.getUTCDay(); // 0 = Sunday
  const back = (day + 6) % 7; // days since Monday
  return new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate() - back));
}

/** "2026-12-14" (UTC). */
export function isoDay(date: Date): string {
  return date.toISOString().slice(0, 10);
}

/** A week slug from a URL: valid only when it is a real date and a Monday. */
export function parseWeek(value: string): Date | null {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return null;
  const d = new Date(`${value}T00:00:00Z`);
  if (Number.isNaN(d.getTime()) || isoDay(d) !== value || d.getUTCDay() !== 1) return null;
  return d;
}

/** "14 Dec 2026". */
export function dayLabel(date: string | Date): string {
  return toDate(date).toLocaleDateString("en-GB", {
    day: "numeric",
    month: "short",
    year: "numeric",
    timeZone: "UTC",
  });
}

/** "Week of 14 Dec 2026". */
export function weekLabel(start: string | Date): string {
  const d = typeof start === "string" && !start.includes("T") ? new Date(`${start}T00:00:00Z`) : toDate(start);
  return `Week of ${dayLabel(d)}`;
}

/** "December 2026" (month is 1-12). */
export function monthLabel(year: number, month: number): string {
  return new Date(Date.UTC(year, month - 1, 1)).toLocaleDateString("en-GB", {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  });
}

export function monthName(month: number): string {
  return new Date(Date.UTC(2000, month - 1, 1)).toLocaleDateString("en-GB", {
    month: "long",
    timeZone: "UTC",
  });
}

/* --- Archive -------------------------------------------------------------- */

export function archiveHref(f: ArchiveFilter & { page?: number } = {}): string {
  let path = ARCHIVE_BASE;
  if (f.week) path += `/week/${f.week}`;
  else if (f.year && f.month) path += `/${f.year}/${String(f.month).padStart(2, "0")}`;
  else if (f.year) path += `/${f.year}`;
  return f.page && f.page > 1 ? `${path}?page=${f.page}` : path;
}

function dated(posts: ArchivePost[]): { post: ArchivePost; at: Date }[] {
  return posts
    .map((post) => ({ post, at: new Date(post.published_at) }))
    .filter(({ at }) => !Number.isNaN(at.getTime()));
}

/** Newest first, by publication date. */
export function sortPosts(posts: ArchivePost[]): ArchivePost[] {
  return [...posts].sort((a, b) => Date.parse(b.published_at) - Date.parse(a.published_at));
}

/** Counts for this week, this month, and every year and month that has posts (newest first). */
export function buildArchiveTree(posts: ArchivePost[], now: Date = new Date()): ArchiveTree {
  const thisWeek = isoDay(weekStart(now));
  const nowYear = now.getUTCFullYear();
  const nowMonth = now.getUTCMonth() + 1;
  let weekCount = 0;
  let monthCount = 0;
  const years = new Map<number, Map<number, number>>();
  for (const { at } of dated(posts)) {
    const y = at.getUTCFullYear();
    const m = at.getUTCMonth() + 1;
    if (isoDay(weekStart(at)) === thisWeek) weekCount += 1;
    if (y === nowYear && m === nowMonth) monthCount += 1;
    const months = years.get(y) ?? new Map<number, number>();
    months.set(m, (months.get(m) ?? 0) + 1);
    years.set(y, months);
  }
  return {
    thisWeek: { start: thisWeek, count: weekCount },
    thisMonth: { year: nowYear, month: nowMonth, count: monthCount },
    years: [...years.entries()]
      .sort(([a], [b]) => b - a)
      .map(([year, months]) => ({
        year,
        count: [...months.values()].reduce((s, n) => s + n, 0),
        months: [...months.entries()]
          .sort(([a], [b]) => b - a)
          .map(([month, count]) => ({ month, count })),
      })),
  };
}

/** The newest `n` Monday-start weeks that have posts, newest first. */
export function recentWeeks(posts: ArchivePost[], n = 4): ArchiveWeek[] {
  const weeks = new Map<string, number>();
  for (const { at } of dated(posts)) {
    const key = isoDay(weekStart(at));
    weeks.set(key, (weeks.get(key) ?? 0) + 1);
  }
  return [...weeks.entries()]
    .sort(([a], [b]) => (a < b ? 1 : a > b ? -1 : 0))
    .slice(0, n)
    .map(([start, count]) => ({ start, count }));
}

/** Posts matching a year, a year+month, or a Monday-start week. */
export function filterPosts(posts: ArchivePost[], f: ArchiveFilter): ArchivePost[] {
  return dated(posts)
    .filter(({ at }) => {
      if (f.week) return isoDay(weekStart(at)) === f.week;
      if (f.year && at.getUTCFullYear() !== f.year) return false;
      if (f.month && at.getUTCMonth() + 1 !== f.month) return false;
      return true;
    })
    .map(({ post }) => post);
}

/* --- Related -------------------------------------------------------------- */

const STOPWORDS = new Set(
  (
    "a an and are as at be but by can do for from has have how if in into is it its " +
    "new not of on or our so than that the their them then there these they this to " +
    "up was we what when where which who why will with you your about after all also " +
    "more most out over use using vs via"
  ).split(" "),
);

/** Lower-case content words (3+ chars, no stopwords) of a title or phrase. */
export function keywords(text: string): Set<string> {
  return new Set(
    text
      .toLowerCase()
      .normalize("NFKD")
      .replace(/[̀-ͯ]/g, "")
      .split(/[^a-z0-9]+/)
      .filter((w) => w.length >= 3 && !STOPWORDS.has(w)),
  );
}

type Relatable = { slug: string; title: string; topics: ArchiveTopic[] };

/**
 * Other posts scored by shared topics (3 each) and shared title keywords
 * (1 each), newest first on ties. Unrelated posts (score 0) are dropped.
 */
export function relatedPosts(current: Relatable, posts: ArchivePost[], n = 5): ArchivePost[] {
  const topics = new Set(current.topics.map((t) => t.slug));
  const words = keywords(current.title);
  return posts
    .filter((p) => p.slug !== current.slug)
    .map((p) => {
      let score = 0;
      for (const t of p.topics) if (topics.has(t.slug)) score += 3;
      for (const w of keywords(p.title)) if (words.has(w)) score += 1;
      return { p, score, at: Date.parse(p.published_at) || 0 };
    })
    .filter((r) => r.score > 0)
    .sort((a, b) => b.score - a.score || b.at - a.at)
    .slice(0, n)
    .map((r) => r.p);
}

export type SitePage = { href: string; label: string; keywords: string[] };

/**
 * Internal site pages whose keywords match the article's topics or title
 * words. `pages` is per-site configuration; nothing is returned unless a
 * keyword actually matches.
 */
export function relatedSitePages(current: Relatable, pages: SitePage[], n = 3): SitePage[] {
  const words = keywords(
    [current.title, ...current.topics.map((t) => `${t.name} ${t.slug}`)].join(" "),
  );
  return pages.filter((p) => p.keywords.some((k) => words.has(k.toLowerCase()))).slice(0, n);
}

/* --- Table of contents ---------------------------------------------------- */

const ENTITIES: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
};

function decodeEntities(s: string): string {
  return s.replace(/&(#x[0-9a-f]+|#\d+|[a-z]+);/gi, (m, e: string) => {
    if (e[0] === "#") {
      const code = e[1] === "x" || e[1] === "X" ? parseInt(e.slice(2), 16) : parseInt(e.slice(1), 10);
      return Number.isFinite(code) ? String.fromCodePoint(code) : m;
    }
    return ENTITIES[e.toLowerCase()] ?? m;
  });
}

function escapeAttr(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
}

export function slugifyHeading(text: string): string {
  const slug = text
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 80)
    .replace(/-+$/g, "");
  return slug || "section";
}

/**
 * Gives every H2/H3 in rendered HTML a stable id (existing ids are kept;
 * duplicates get -2, -3 …) and returns the outline. Runs on the server so
 * the anchors work without JavaScript.
 */
export function extractToc(html: string): { html: string; toc: TocItem[] } {
  const toc: TocItem[] = [];
  // Ids already in the document, so a generated one never collides with them.
  const used = new Set<string>(
    [...html.matchAll(/\sid\s*=\s*(?:"([^"]*)"|'([^']*)')/gi)].map((m) => m[1] ?? m[2] ?? ""),
  );
  const out = html.replace(
    /<h([23])(\s[^>]*)?>([\s\S]*?)<\/h\1\s*>/gi,
    (_m, level: string, attrs: string | undefined, inner: string) => {
      const text = decodeEntities(inner.replace(/<[^>]*>/g, "")).replace(/\s+/g, " ").trim();
      const existing = attrs?.match(/\sid\s*=\s*(?:"([^"]*)"|'([^']*)')/i);
      let id = existing ? (existing[1] ?? existing[2] ?? "") : "";
      let rest = attrs ?? "";
      if (!id) {
        const base = slugifyHeading(text);
        id = base;
        for (let n = 2; used.has(id); n += 1) id = `${base}-${n}`;
        rest = ` id="${escapeAttr(id)}"${rest}`;
      }
      used.add(id);
      if (text) toc.push({ id, text, level: level === "2" ? 2 : 3 });
      return `<h${level}${rest}>${inner}</h${level}>`;
    },
  );
  return { html: out, toc };
}
