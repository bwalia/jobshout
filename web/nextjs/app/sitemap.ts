import type { MetadataRoute } from "next";
import { CANONICAL_ORIGIN, isIndexableHost, requestHost } from "@/lib/site-indexing";
import { CHANGELOG } from "@/lib/changelog";

export const dynamic = "force-dynamic";

/** Public, indexable pages only. Non-production rings list nothing. */
export default function sitemap(): MetadataRoute.Sitemap {
  if (!isIndexableHost(requestHost())) return [];
  const latest = CHANGELOG.map((e) => e.date).sort().at(-1);
  return [
    { url: `${CANONICAL_ORIGIN}/`, changeFrequency: "weekly", priority: 1 },
    {
      url: `${CANONICAL_ORIGIN}/changelog`,
      lastModified: latest ? new Date(latest) : undefined,
      changeFrequency: "weekly",
      priority: 0.5,
    },
  ];
}
