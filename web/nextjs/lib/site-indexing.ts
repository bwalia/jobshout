import { headers } from "next/headers";

/**
 * The same web image serves every ring (int, test, acc, prod), so whether a
 * request may be indexed depends on the host it arrived on, not on the build.
 * Only the production hosts are indexable; every other ring tells crawlers to
 * stay out, so int/test/acc never compete with jobshout.co.uk in search.
 */
export const CANONICAL_ORIGIN = "https://jobshout.co.uk";

const INDEXABLE_HOSTS = new Set(["jobshout.co.uk", "www.jobshout.co.uk"]);

export function isIndexableHost(host: string | null | undefined): boolean {
  if (!host) return false;
  const name = host.split(",")[0].trim().toLowerCase().replace(/:\d+$/, "");
  return INDEXABLE_HOSTS.has(name);
}

/** The host this request came in on, as the ingress forwarded it. */
export function requestHost(): string | null {
  const h = headers();
  return h.get("x-forwarded-host") ?? h.get("host");
}
