"use client";

import { useEffect, useRef } from "react";
import { useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { jobKeys, useJobsSummary } from "@/lib/hooks/useJobs";
import { finishedMessage, jobResultLink } from "@/lib/jobs";
import { useAuthStore } from "@/lib/store/auth-store";

/**
 * Tells you when a task you started finishes or fails, wherever you are in
 * the app ("Your video is ready. View"). Mounted once, in the app shell.
 */
export function JobToasts() {
  const router = useRouter();
  const qc = useQueryClient();
  const signedIn = useAuthStore((s) => s.isAuthenticated);
  const { data } = useJobsSummary(signedIn);
  const seen = useRef<Set<string>>(new Set());

  useEffect(() => {
    const fresh = (data?.finished ?? []).filter((j) => !seen.current.has(j.id));
    if (fresh.length === 0) return;
    for (const j of fresh) {
      seen.current.add(j.id);
      const link = jobResultLink(j);
      const open = () => {
        if (link?.external) window.open(link.href, "_blank", "noopener,noreferrer");
        else router.push(link?.href ?? `/panel/tasks?job=${j.id}`);
      };
      const opts = { action: { label: "View", onClick: open }, duration: 10000 };
      if (j.status === "failed") toast.error(finishedMessage(j), opts);
      else toast.success(finishedMessage(j), opts);
    }
    void qc.invalidateQueries({ queryKey: jobKeys.lists() });
  }, [data, qc, router]);

  return null;
}
