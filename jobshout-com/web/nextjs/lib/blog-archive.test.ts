import { describe, expect, it } from "vitest";
import {
  archiveHref,
  buildArchiveTree,
  extractToc,
  filterPosts,
  isoDay,
  monthLabel,
  parseWeek,
  recentWeeks,
  relatedPosts,
  relatedSitePages,
  weekLabel,
  weekStart,
  type ArchivePost,
} from "@/lib/blog-archive";

function post(slug: string, published_at: string, title = slug, topics: string[] = []): ArchivePost {
  return {
    slug,
    title,
    kind: "article",
    summary: "",
    topics: topics.map((t) => ({ slug: t, name: t.toUpperCase() })),
    published_at,
  };
}

describe("weeks", () => {
  it("starts weeks on Monday (UTC)", () => {
    expect(isoDay(weekStart("2026-12-14T09:00:00Z"))).toBe("2026-12-14"); // Monday
    expect(isoDay(weekStart("2026-12-20T23:59:59Z"))).toBe("2026-12-14"); // Sunday
    expect(isoDay(weekStart("2026-12-21T00:00:00Z"))).toBe("2026-12-21");
    expect(isoDay(weekStart("2027-01-01T12:00:00Z"))).toBe("2026-12-28"); // across a year
  });

  it("labels weeks and months", () => {
    expect(weekLabel("2026-12-14")).toBe("Week of 14 Dec 2026");
    expect(monthLabel(2026, 12)).toBe("December 2026");
  });

  it("only accepts real Mondays as week slugs", () => {
    expect(parseWeek("2026-12-14")).not.toBeNull();
    expect(parseWeek("2026-12-15")).toBeNull();
    expect(parseWeek("2026-02-30")).toBeNull();
    expect(parseWeek("nope")).toBeNull();
  });
});

const posts = [
  post("a", "2026-12-15T10:00:00Z", "Agents in hiring", ["ai"]),
  post("b", "2026-12-02T10:00:00Z", "Salary trends for engineers", ["jobs"]),
  post("c", "2026-11-20T10:00:00Z", "AI agents for recruiters", ["ai", "jobs"]),
  post("d", "2025-06-01T10:00:00Z", "Remote work", ["remote"]),
  post("bad", "not a date"),
];

describe("archive tree", () => {
  const tree = buildArchiveTree(posts, new Date("2026-12-16T12:00:00Z"));

  it("counts this week and this month", () => {
    expect(tree.thisWeek).toEqual({ start: "2026-12-14", count: 1 });
    expect(tree.thisMonth).toEqual({ year: 2026, month: 12, count: 2 });
  });

  it("groups years and months newest first, only where posts exist", () => {
    expect(tree.years).toEqual([
      { year: 2026, count: 3, months: [{ month: 12, count: 2 }, { month: 11, count: 1 }] },
      { year: 2025, count: 1, months: [{ month: 6, count: 1 }] },
    ]);
  });

  it("lists the newest weeks that have posts", () => {
    expect(recentWeeks(posts, 2)).toEqual([
      { start: "2026-12-14", count: 1 },
      { start: "2026-11-30", count: 1 },
    ]);
  });

  it("filters by year, month and week", () => {
    expect(filterPosts(posts, { year: 2026 }).map((p) => p.slug)).toEqual(["a", "b", "c"]);
    expect(filterPosts(posts, { year: 2026, month: 11 }).map((p) => p.slug)).toEqual(["c"]);
    expect(filterPosts(posts, { week: "2026-11-30" }).map((p) => p.slug)).toEqual(["b"]);
  });

  it("builds archive URLs", () => {
    expect(archiveHref()).toBe("/insights/archive");
    expect(archiveHref({ year: 2026 })).toBe("/insights/archive/2026");
    expect(archiveHref({ year: 2026, month: 3, page: 2 })).toBe("/insights/archive/2026/03?page=2");
    expect(archiveHref({ week: "2026-12-14" })).toBe("/insights/archive/week/2026-12-14");
  });
});

describe("related", () => {
  it("scores topics over keywords and drops unrelated posts", () => {
    const current = { slug: "x", title: "How agents change hiring", topics: [{ slug: "ai", name: "AI" }] };
    const related = relatedPosts(current, [...posts, post("x", "2026-12-16T00:00:00Z")]);
    // a: topic (3) + "agents","hiring" (2) = 5; c: topic (3) + "agents" (1) = 4; b, d: 0.
    expect(related.map((p) => p.slug)).toEqual(["a", "c"]);
  });

  it("breaks ties by recency", () => {
    const current = { slug: "x", title: "Unrelated", topics: [{ slug: "jobs", name: "Jobs" }] };
    expect(relatedPosts(current, posts).map((p) => p.slug)).toEqual(["b", "c"]);
  });

  it("matches site pages only on a real keyword", () => {
    const pages = [
      { href: "/jobs", label: "Jobs", keywords: ["hiring"] },
      { href: "/agents", label: "Agents", keywords: ["agents"] },
      { href: "/pricing", label: "Pricing", keywords: ["pricing"] },
    ];
    const current = { slug: "x", title: "How agents change hiring", topics: [] };
    expect(relatedSitePages(current, pages).map((p) => p.href)).toEqual(["/jobs", "/agents"]);
  });
});

describe("table of contents", () => {
  it("adds unique ids to h2/h3, keeps existing ids and indents h3", () => {
    const { html, toc } = extractToc(
      '<p>intro</p><h2>Why it matters</h2><h3 class="x">Costs &amp; <em>risks</em></h3>' +
        '<h2>Why it matters</h2><h2 id="kept">Kept</h2><h4>Ignored</h4>',
    );
    expect(toc).toEqual([
      { id: "why-it-matters", text: "Why it matters", level: 2 },
      { id: "costs-risks", text: "Costs & risks", level: 3 },
      { id: "why-it-matters-2", text: "Why it matters", level: 2 },
      { id: "kept", text: "Kept", level: 2 },
    ]);
    expect(html).toContain('<h2 id="why-it-matters">Why it matters</h2>');
    expect(html).toContain('<h3 id="costs-risks" class="x">Costs &amp; <em>risks</em></h3>');
    expect(html).toContain('<h2 id="why-it-matters-2">');
    expect(html).toContain('<h2 id="kept">Kept</h2>');
    expect(html).toContain("<h4>Ignored</h4>");
  });

  it("never collides with an id already in the document", () => {
    const { toc } = extractToc('<div id="intro"></div><h2>Intro</h2>');
    expect(toc[0].id).toBe("intro-2");
  });
});
