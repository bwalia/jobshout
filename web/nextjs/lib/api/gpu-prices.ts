import { apiClient } from "@/lib/api/client";

/** All money is pence ex VAT. The shop (OpsAPI) does the sums; the page only shows them. */
export interface GpuSource {
  name: string;
  url: string;
  price_ex_vat_minor: number | null;
  availability: string | null;
  fetched_at: string | null;
  used: boolean;
  excluded_reason: string | null;
}
export interface GpuAlert {
  code: string;
  message: string;
}
/** A workstation or server whose price moves with the GPU's. */
export interface GpuImpact {
  product_uuid: string;
  name: string;
  from_price_minor: number;
  new_from_price_minor: number;
}
export type GpuOutcome =
  | "propose"
  | "unchanged"
  | "below_cost"
  | "insufficient_data"
  | "unreliable_data"
  | "quote_only"
  | "supplier_priced"
  | "already_rejected";
export interface GpuItem {
  product_uuid: string;
  sku: string;
  name: string;
  current_price_minor: number;
  outcome: GpuOutcome;
  reason: string;
  median_minor: number | null;
  target_minor: number | null;
  change_pct: number | null;
  market_diff_pct: number | null;
  sources: GpuSource[] | null;
  alerts: GpuAlert[] | null;
  impact: GpuImpact[] | null;
}
export interface GpuRun {
  id: string;
  source: "schedule" | "person";
  status: "running" | "completed" | "failed";
  error?: string;
  created_at: string;
  report?: {
    summary: { products: number; proposed: number; unchanged: number; needs_attention: number; quote_only: number };
    items: GpuItem[] | null;
  };
}
export interface GpuChange {
  uuid: string;
  product_uuid: string;
  product_name: string;
  old_price_minor: number;
  new_price_minor: number;
  change_pct: number | null;
  status: string;
  reason: string | null;
  decided_by: string | null;
  decided_at: string | null;
  decision_note: string | null;
  created_at: string;
  details: { median_minor: number | null; sources: GpuSource[] | null; alerts: GpuAlert[] | null; impact: GpuImpact[] | null };
}
export interface GpuPoint {
  at: string;
  current_price_minor: number;
  median_minor: number | null;
  target_minor: number | null;
}

const ROOT = "/gpu-prices";

export const getLatest = async () => (await apiClient.get<{ run: GpuRun | null }>(`${ROOT}/latest`)).data.run;
export const listRuns = async () => (await apiClient.get<{ runs: GpuRun[] | null }>(`${ROOT}/runs`)).data.runs ?? [];
export const startRun = async () => (await apiClient.post<{ run: GpuRun }>(`${ROOT}/runs`)).data.run;
export const listChanges = async () =>
  (await apiClient.get<{ changes: GpuChange[] | null }>(`${ROOT}/changes`)).data.changes ?? [];
export const getHistory = async (product: string) =>
  (await apiClient.get<{ points: GpuPoint[] | null }>(`${ROOT}/products/${product}/history`)).data.points ?? [];
export const decide = async (v: { id: string; approve: boolean; note: string }) =>
  (await apiClient.post<GpuChange>(`${ROOT}/changes/${v.id}/${v.approve ? "approve" : "reject"}`, { note: v.note })).data;
