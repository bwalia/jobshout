"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api/client";
import { useAuthStore } from "@/lib/store/auth-store";

export interface OrgSettings {
  /** Hide the Admin / Infra specialists from the Agents page. */
  hide_admin_agents: boolean;
}

export interface Organization {
  id: string;
  name: string;
  slug: string;
  settings?: OrgSettings;
}

const orgKey = (id: string) => ["organization", id] as const;

/** The signed-in user's organisation. */
export function useOrganization() {
  const orgId = useAuthStore((s) => s.user?.org_id) ?? "";
  return useQuery({
    queryKey: orgKey(orgId),
    queryFn: async () => (await apiClient.get<Organization>(`/organizations/${orgId}`)).data,
    enabled: Boolean(orgId),
    staleTime: 60_000,
  });
}

/** Saves the name and/or settings (owner or admin only; the server checks). */
export function useUpdateOrganization() {
  const orgId = useAuthStore((s) => s.user?.org_id) ?? "";
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (patch: { name?: string; settings?: OrgSettings }) =>
      (await apiClient.put<Organization>(`/organizations/${orgId}`, patch)).data,
    onSuccess: (org) => qc.setQueryData(orgKey(orgId), org),
  });
}
