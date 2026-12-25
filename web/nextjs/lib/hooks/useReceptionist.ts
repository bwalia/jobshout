"use client";

import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { toast } from "sonner";
import * as api from "@/lib/api/receptionist";
import { apiErrorMessage } from "@/lib/api/client";
import type { Call } from "@/lib/types/receptionist";

/** Everything under a business is keyed by it, so one never shows another's. */
export const receptionistKeys = {
  all: ["receptionist"] as const,
  businesses: () => [...receptionistKeys.all, "businesses"] as const,
  usage: () => [...receptionistKeys.all, "usage"] as const,
  channels: () => [...receptionistKeys.all, "channels"] as const,
  business: (b: string) => [...receptionistKeys.all, "business", b] as const,
  part: (b: string, part: string, ...rest: string[]) => [...receptionistKeys.business(b), part, ...rest] as const,
};
const keys = receptionistKeys;

export const useBusinesses = () => useQuery({ queryKey: keys.businesses(), queryFn: api.listBusinesses, retry: false });
export const useReceptionistStatus = () =>
  useQuery({ queryKey: [...keys.all, "status"], queryFn: api.getStatus, staleTime: 5 * 60_000 });
export const useReceptionistUsage = () => useQuery({ queryKey: keys.usage(), queryFn: api.getUsage, refetchInterval: 30_000 });
export const useAlertChannels = () => useQuery({ queryKey: keys.channels(), queryFn: api.listAlertChannels });
export const useSetup = (b: string) => useQuery({ queryKey: keys.part(b, "setup"), queryFn: () => api.getSetup(b) });
export const useNumbers = (b: string) => useQuery({ queryKey: keys.part(b, "numbers"), queryFn: () => api.listNumbers(b) });
export const useTransfers = (b: string) =>
  useQuery({ queryKey: keys.part(b, "transfers"), queryFn: () => api.listTransfers(b) });
export const useEntries = (b: string) => useQuery({ queryKey: keys.part(b, "entries"), queryFn: () => api.listEntries(b) });
export const useQuotes = (b: string) => useQuery({ queryKey: keys.part(b, "quotes"), queryFn: () => api.listQuotes(b) });

const unfinished = (c: Call) => !c.wrapped_at;

/** Newest first. Looks again sooner while a call is live or being written up. */
export const useCalls = (b: string, outcome: string) =>
  useInfiniteQuery({
    queryKey: keys.part(b, "calls", outcome),
    queryFn: ({ pageParam }) => api.listCalls(b, outcome, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.length < api.CALLS_PAGE ? undefined : last[last.length - 1].started_at),
    refetchInterval: (q) => (q.state.data?.pages.some((p) => p.some(unfinished)) ? 5_000 : 30_000),
  });
export const useCall = (b: string, id: string) =>
  useQuery({
    queryKey: keys.part(b, "call", id),
    queryFn: () => api.getCall(b, id),
    refetchInterval: (q) => (q.state.data && unfinished(q.state.data.call) ? 5_000 : false),
  });
export const useLeads = (b: string, status: string) =>
  useQuery({ queryKey: keys.part(b, "leads", status), queryFn: () => api.listLeads(b, status), refetchInterval: 30_000 });
export const useLead = (b: string, id: string) =>
  useQuery({ queryKey: keys.part(b, "lead", id), queryFn: () => api.getLead(b, id) });

/** Runs a change, says how it went, and reloads what it may have touched. */
export function useReceptionistAction<V, R>(
  run: (v: V) => Promise<R>,
  said: { done: string; failed: string; hideReason?: boolean },
  touches: readonly QueryKey[] = [keys.all]
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: run,
    onSuccess: async () => {
      toast.success(said.done);
      await Promise.all(touches.map((queryKey) => qc.invalidateQueries({ queryKey })));
    },
    onError: (e) => toast.error(said.hideReason ? said.failed : apiErrorMessage(e, said.failed)),
  });
}
