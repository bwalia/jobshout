"use client";

import { useHealth } from "@/lib/hooks/useHealth";
import { formatDeployIdentity, shortSha } from "@/lib/deploy-identity";

// Bottom-right corner of the auth pages: "v1.0.302 · c82fc12", with the full
// operator line (ring · version · commit · build · deployed at) in a tooltip
// on hover or keyboard focus. Renders nothing until /health answers.
export function AuthDeployStamp() {
  const { data } = useHealth();
  const full = formatDeployIdentity(data);
  if (!full) return null;

  const version = data?.version?.trim();
  const short = [version && version !== "latest" ? version : undefined, shortSha(data?.git_sha)]
    .filter(Boolean)
    .join(" · ");

  return (
    <span
      tabIndex={0}
      aria-label={`Build: ${full}`}
      className="group absolute bottom-3 right-4 rounded font-mono text-[11px] text-[#757062] outline-none focus-visible:ring-2 focus-visible:ring-[#2a3f8a]"
    >
      {short || full}
      <span
        role="tooltip"
        className="pointer-events-none absolute bottom-full right-0 mb-2 hidden whitespace-nowrap rounded-md bg-[#16213a] px-2.5 py-1.5 text-[11px] text-white shadow-lg group-hover:block group-focus-visible:block"
      >
        {full}
      </span>
    </span>
  );
}
