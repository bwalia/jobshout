import { navigate } from "@/lib/navigate";
import axios from "axios";
import { apiClient } from "@/lib/api/client";
import type {
  AccessMode,
  AccessReason,
  AccessRule,
  CheckItem,
  CheckResult,
  KeyTestResult,
  ModelAccessState,
  ModelAlternative,
  ModelKind,
  UsageMeter,
} from "@/lib/types/model-access";

export async function getModelAccess(): Promise<ModelAccessState> {
  const { data } = await apiClient.get<ModelAccessState>("/model-access");
  return data;
}

export async function checkModelAccess(items: CheckItem[]): Promise<CheckResult[]> {
  if (items.length === 0) return [];
  const { data } = await apiClient.post<{ results: CheckResult[] }>("/model-access/check", { items });
  return data.results;
}

export async function setAccessMode(provider: string, access_mode: AccessMode): Promise<ModelAccessState> {
  const { data } = await apiClient.put<ModelAccessState>(`/model-access/providers/${provider}/mode`, { access_mode });
  return data;
}

export async function saveProviderKey(provider: string, api_key: string): Promise<ModelAccessState> {
  const { data } = await apiClient.put<ModelAccessState>(`/model-access/providers/${provider}/key`, { api_key });
  return data;
}

export async function deleteProviderKey(provider: string): Promise<ModelAccessState> {
  const { data } = await apiClient.delete<ModelAccessState>(`/model-access/providers/${provider}/key`);
  return data;
}

export async function testProviderKey(provider: string, model?: string): Promise<KeyTestResult> {
  const { data } = await apiClient.post<KeyTestResult>(
    `/model-access/providers/${provider}/test`,
    model ? { model } : undefined
  );
  return data;
}

/** Models of the same kind the org can use now, best substitutes first. */
export async function getAlternatives(q: {
  kind: ModelKind;
  provider?: string;
  model?: string;
  code?: string;
  limit?: number;
}): Promise<ModelAlternative[]> {
  const { data } = await apiClient.get<{ alternatives: ModelAlternative[] }>("/models/available-alternatives", {
    params: q,
  });
  return data.alternatives ?? [];
}

/** This month's use of each allowance in the org's plan. */
export async function getUsage(): Promise<UsageMeter[]> {
  const { data } = await apiClient.get<{ meters: UsageMeter[] }>("/model-access/usage");
  return data.meters ?? [];
}

export async function startCheckout(plan_code: string): Promise<string> {
  const { data } = await apiClient.post<{ url: string }>("/billing/checkout", { plan_code });
  return data.url;
}

export async function openBillingPortal(): Promise<string> {
  const { data } = await apiClient.post<{ url: string }>("/billing/portal");
  return data.url;
}

export async function upsertAccessRule(rule: Omit<AccessRule, "id">): Promise<AccessRule> {
  const { data } = await apiClient.put<AccessRule>("/admin/model-access/rules", rule);
  return data;
}

export async function deleteAccessRule(id: string): Promise<void> {
  await apiClient.delete(`/admin/model-access/rules/${id}`);
}

export async function setOrgSubscription(
  orgId: string,
  body: { plan_code: string; status: string; current_period_end?: string | null }
): Promise<void> {
  await apiClient.put(`/admin/model-access/subscriptions/${orgId}`, body);
}

const ACCESS_REASONS: AccessReason[] = [
  "SUBSCRIPTION_REQUIRED",
  "PLAN_UPGRADE_REQUIRED",
  "OWN_KEY_MISSING",
  "OWN_KEY_INVALID",
  "PLAN_LIMIT_REACHED",
];

/** The model-access reason code of a failed request (402/403), if it was one. */
export function accessReasonOf(err: unknown): AccessReason | null {
  if (!axios.isAxiosError(err)) return null;
  const code = (err.response?.data as { code?: string } | undefined)?.code;
  return ACCESS_REASONS.includes(code as AccessReason) ? (code as AccessReason) : null;
}

/** What to do about each reason, for toasts and lock tooltips. */
export const ACCESS_ACTION: Record<AccessReason, string> = {
  SUBSCRIPTION_REQUIRED: "Subscribe to JobShout, or add your own API key for this provider.",
  PLAN_UPGRADE_REQUIRED: "Upgrade your plan, or add your own API key for this provider.",
  OWN_KEY_MISSING: "Add your API key for this provider, or switch it to the JobShout subscription.",
  OWN_KEY_INVALID: "Fix your API key for this provider, or switch it to the JobShout subscription.",
  PLAN_LIMIT_REACHED: "This month's allowance for this model is used up. Pick another model or upgrade.",
};

export const MODEL_ACCESS_PAGE = "/panel/llm-providers";

/**
 * Toast a failed request. A model-access refusal (402/403 with a reason code)
 * gets its action and a link to Models & providers; anything else, the
 * server's message.
 */
export function toastAccessAwareError(
  toast: { error: (msg: string, opts?: { description?: string; action?: { label: string; onClick: () => void } }) => unknown },
  err: unknown,
  message: string
): void {
  const reason = accessReasonOf(err);
  if (!reason) {
    toast.error(message);
    return;
  }
  toast.error(message, {
    description: ACCESS_ACTION[reason],
    action: {
      label: "Models & providers",
      onClick: () => {
        navigate(MODEL_ACCESS_PAGE);
      },
    },
  });
}
