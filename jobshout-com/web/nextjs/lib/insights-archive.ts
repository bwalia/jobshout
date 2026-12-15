/**
 * The Insights archive index, server-side: native items from the API plus
 * published OpsAPI posts, merged the way the detail page resolves a slug
 * (a native item wins). Fetched once per request — the detail page's sidebar
 * and the archive pages share it via React `cache` — and cached across
 * requests under the existing "insights" / "opsapi-posts" tags, so publishing,
 * editing or removing a post updates every count on the next revalidation.
 */

import { cache } from "react";
import { sortPosts, type ArchivePost } from "@/lib/blog-archive";
import { listArchive, type InsightArchiveEntry } from "@/lib/insights";
import { listOpsapiArchive } from "@/lib/opsapi";

export type ArchiveIndex = {
  posts: ArchivePost[];
  /** False when the main API could not be read, so counts may be short. */
  complete: boolean;
};

function toPost(e: InsightArchiveEntry): ArchivePost {
  return {
    slug: e.slug,
    title: e.title,
    kind: e.kind,
    summary: e.summary,
    topics: e.topics.map((t) => ({ slug: t.slug, name: t.name })),
    published_at: e.published_at,
    updated_at: e.updated_at,
  };
}

export const loadArchiveIndex = cache(async (): Promise<ArchiveIndex> => {
  const [native, external] = await Promise.all([
    listArchive().catch(() => null),
    listOpsapiArchive(),
  ]);
  const seen = new Set<string>();
  const posts: ArchivePost[] = [];
  for (const e of [...(native ?? []), ...external]) {
    if (seen.has(e.slug)) continue;
    seen.add(e.slug);
    posts.push(toPost(e));
  }
  return { posts: sortPosts(posts), complete: native !== null };
});
