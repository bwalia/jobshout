"use client";

import { useEffect, useMemo, useState } from "react";
import { useProjects } from "@/lib/hooks/useProjects";

const STORAGE_KEY = "jobshout.launch-project";

function remembered(): string {
  if (typeof window === "undefined") return "";
  try {
    return window.localStorage.getItem(STORAGE_KEY) ?? "";
  } catch {
    return "";
  }
}

/**
 * The project a launch outside the board (Outputs, an agent's tab) files its
 * task under. Every task belongs to a project, so these launches need one too:
 * the last one picked here if it still exists, else the newest project.
 */
export function useLaunchProject() {
  const { data, isLoading } = useProjects({ per_page: 100 });
  const projects = useMemo(() => data?.data ?? [], [data]);
  const [picked, setPicked] = useState("");

  useEffect(() => {
    setPicked(remembered());
  }, []);

  const projectId = projects.some((p) => p.id === picked)
    ? picked
    : (projects[0]?.id ?? "");

  function setProjectId(id: string) {
    setPicked(id);
    try {
      window.localStorage.setItem(STORAGE_KEY, id);
    } catch {
      // Private mode: the choice lasts until the page closes.
    }
  }

  return { projects, projectId, setProjectId, isLoading };
}
