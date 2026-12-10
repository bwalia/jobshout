"use client";

import { useCallback, useEffect, useState } from "react";

const STORAGE_KEY = "jobshout.pinned-agents";

function read(): string[] {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    const ids: unknown = raw ? JSON.parse(raw) : [];
    return Array.isArray(ids) ? ids.filter((v): v is string => typeof v === "string") : [];
  } catch {
    return [];
  }
}

/** Agents pinned to the top of the Agents page, kept in this browser. */
export function usePinnedAgents() {
  const [pinned, setPinned] = useState<string[]>([]);

  useEffect(() => {
    setPinned(read());
  }, []);

  const toggle = useCallback((id: string) => {
    setPinned((prev) => {
      const next = prev.includes(id) ? prev.filter((p) => p !== id) : [...prev, id];
      try {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
      } catch {
        // Private mode: the pin lasts until the page closes.
      }
      return next;
    });
  }, []);

  return { pinned: new Set(pinned), toggle };
}
