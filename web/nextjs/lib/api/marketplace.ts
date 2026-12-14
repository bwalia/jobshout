import { apiClient } from "./client";

export interface MarketplaceAgent {
  /** A uuid, or "builtin:<name>" for a built-in agent offered as a template. */
  id: string;
  name: string;
  role: string;
  description: string;
  category: string;
  model_provider: string;
  model_name: string;
  system_prompt: string;
  author_id: string | null;
  downloads: number;
  rating: number;
  is_public: boolean;
  created_at: string;
  updated_at: string;
  /** Template only: the built-in it comes from. */
  builtin?: string;
  /** Template only: a copy keeps the specialist's tools. */
  clonable?: boolean;
  /** Template only: this organisation's own agent of that kind. */
  agent_id?: string;
}

export async function getMarketplaceAgents(
  category?: string
): Promise<MarketplaceAgent[]> {
  const params = category ? { category } : {};
  const { data } = await apiClient.get<MarketplaceAgent[]>("/marketplace", {
    params,
  });
  return data;
}

export async function getMarketplaceAgent(
  id: string
): Promise<MarketplaceAgent> {
  const { data } = await apiClient.get<MarketplaceAgent>(
    `/marketplace/${id}`
  );
  return data;
}

export async function importMarketplaceAgent(
  id: string
): Promise<{ id: string; message: string; existing?: boolean }> {
  const { data } = await apiClient.post<{ id: string; message: string; existing?: boolean }>(
    `/marketplace/${id}/import`
  );
  return data;
}
