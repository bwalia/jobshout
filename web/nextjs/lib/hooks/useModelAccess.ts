import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { apiErrorMessage } from "@/lib/api/client";
import {
  checkModelAccess,
  deleteAccessRule,
  deleteProviderKey,
  getAlternatives,
  getModelAccess,
  getUsage,
  saveProviderKey,
  setAccessMode,
  setOrgSubscription,
  testProviderKey,
  upsertAccessRule,
} from "@/lib/api/model-access";
import type { AccessDecision, AccessMode, AccessRule, CheckItem, ModelKind } from "@/lib/types/model-access";

export const modelAccessKeys = {
  all: ["model-access"] as const,
  state: () => [...modelAccessKeys.all, "state"] as const,
  check: (items: CheckItem[]) => [...modelAccessKeys.all, "check", items] as const,
  usage: () => [...modelAccessKeys.all, "usage"] as const,
  alternatives: (q: object) => [...modelAccessKeys.all, "alternatives", q] as const,
};

/** This month's plan allowances and their use, for the usage meters. */
export function useUsage(enabled = true) {
  return useQuery({ queryKey: modelAccessKeys.usage(), queryFn: getUsage, staleTime: 30_000, enabled });
}

/** Up to three models usable now in place of one that failed. */
export function useAlternatives(
  q: { kind: ModelKind; provider?: string; model?: string; code?: string } | null
) {
  return useQuery({
    queryKey: modelAccessKeys.alternatives(q ?? {}),
    queryFn: () => getAlternatives({ ...q!, limit: 3 }),
    enabled: q !== null,
    staleTime: 15_000,
  });
}

export function useModelAccess() {
  return useQuery({ queryKey: modelAccessKeys.state(), queryFn: getModelAccess, staleTime: 30_000 });
}

/** The lock state of each model, keyed `${kind}:${provider}:${model}`. */
export function useModelLocks(items: CheckItem[]) {
  const query = useQuery({
    queryKey: modelAccessKeys.check(items),
    queryFn: () => checkModelAccess(items),
    enabled: items.length > 0,
    staleTime: 30_000,
  });
  const map = new Map<string, AccessDecision>();
  for (const r of query.data ?? []) map.set(lockKey(r), r.decision);
  return { ...query, locks: map };
}

export function lockKey(i: CheckItem): string {
  return `${i.kind}:${i.provider}:${i.model}`;
}

function useAccessMutation<V>(fn: (v: V) => Promise<unknown>, ok: string, fail: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: modelAccessKeys.all });
      if (ok) toast.success(ok);
    },
    onError: (e) => toast.error(apiErrorMessage(e, fail)),
  });
}

export function useSetAccessMode() {
  return useAccessMutation(
    (v: { provider: string; mode: AccessMode }) => setAccessMode(v.provider, v.mode),
    "Access updated",
    "Could not change access"
  );
}

export function useSaveProviderKey() {
  return useAccessMutation(
    (v: { provider: string; key: string }) => saveProviderKey(v.provider, v.key),
    "Key saved",
    "Could not save the key"
  );
}

export function useDeleteProviderKey() {
  return useAccessMutation((provider: string) => deleteProviderKey(provider), "Key removed", "Could not remove the key");
}

export function useTestProviderKey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (provider: string) => testProviderKey(provider),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: modelAccessKeys.all });
      if (r.ok) toast.success("Connection works");
      else toast.error(r.error || "The provider rejected the request");
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Could not test the key")),
  });
}

export function useUpsertAccessRule() {
  return useAccessMutation((r: Omit<AccessRule, "id">) => upsertAccessRule(r), "Rule saved", "Could not save the rule");
}

export function useDeleteAccessRule() {
  return useAccessMutation((id: string) => deleteAccessRule(id), "Rule removed", "Could not remove the rule");
}

export function useSetOrgSubscription() {
  return useAccessMutation(
    (v: { orgId: string; plan_code: string; status: string; current_period_end?: string | null }) =>
      setOrgSubscription(v.orgId, v),
    "Subscription set",
    "Could not set the subscription"
  );
}
