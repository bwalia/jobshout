import type { MetadataRoute } from "next";
import { archiveHref, buildArchiveTree } from "@/lib/blog-archive";
import { listInsights, siteUrl } from "@/lib/insights";
import { loadArchiveIndex } from "@/lib/insights-archive";
import { CROSS_INDUSTRY, entryHref, industryHref, listApps, listIndustries } from "@/lib/showcase";

export const dynamic = "force-dynamic";

export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const base = siteUrl();
  const fixed: MetadataRoute.Sitemap = ["", "/jobs", "/showcase", "/agents", "/insights", "/newsletter", "/post-job"].map((p) => ({
    url: `${base}${p}`,
    changeFrequency: "daily",
  }));
  // The Insights archive: the index, then every year and month that has posts.
  const archive = await loadArchiveIndex()
    .then(({ posts }) => {
      const tree = buildArchiveTree(posts);
      const hrefs = [archiveHref()];
      for (const y of tree.years) {
        hrefs.push(archiveHref({ year: y.year }));
        for (const m of y.months) hrefs.push(archiveHref({ year: y.year, month: m.month }));
      }
      return hrefs.map((href) => ({ url: `${base}${href}`, changeFrequency: "weekly" as const }));
    })
    .catch(() => [] as MetadataRoute.Sitemap);
  try {
    const items = [];
    // 50 per page is the API ceiling; a few pages covers the archive for now.
    for (let offset = 0; offset < 500; offset += 50) {
      const page = await listInsights({ limit: 50, offset });
      items.push(...page.data);
      if (items.length >= page.total || page.data.length === 0) break;
    }
    const apps = [];
    for (const kind of ["app", "agent", "team"] as const) {
      let seen = 0;
      for (let offset = 0; offset < 500; offset += 50) {
        const page = await listApps({ kind, limit: 50, offset }).catch(() => ({ data: [], total: 0 }));
        apps.push(...page.data);
        seen += page.data.length;
        if (seen >= page.total || page.data.length === 0) break;
      }
    }
    // Industry pages with something on them; empty ones are thin content.
    const tree = await listIndustries().catch(() => []);
    const sectors = tree
      .flatMap((n) => [n, ...n.verticals])
      .filter((n) => n.count > 0 && n.slug !== CROSS_INDUSTRY);
    return [
      ...fixed,
      ...archive,
      ...sectors.map((n) => ({
        url: `${base}${industryHref(n.slug)}`,
        changeFrequency: "weekly" as const,
      })),
      ...apps.map((a) => ({
        url: `${base}${entryHref(a)}`,
        lastModified: a.updated_at,
        changeFrequency: "weekly" as const,
      })),
      ...items.map((i) => ({
        url: `${base}/insights/${i.slug}`,
        lastModified: i.updated_at,
        changeFrequency: "weekly" as const,
      })),
    ];
  } catch {
    return [...fixed, ...archive];
  }
}
