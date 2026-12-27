import type { MetadataRoute } from "next";
import { CANONICAL_ORIGIN, isIndexableHost, requestHost } from "@/lib/site-indexing";

// Per request: the answer depends on which ring's host was asked.
export const dynamic = "force-dynamic";

export default function robots(): MetadataRoute.Robots {
  if (!isIndexableHost(requestHost())) {
    return { rules: { userAgent: "*", disallow: "/" } };
  }
  return {
    rules: {
      userAgent: "*",
      allow: "/",
      // The app itself sits behind sign-in; shared views are links, not pages.
      disallow: ["/api/", "/panel/", "/v/", "/call/"],
    },
    sitemap: `${CANONICAL_ORIGIN}/sitemap.xml`,
    host: CANONICAL_ORIGIN,
  };
}
