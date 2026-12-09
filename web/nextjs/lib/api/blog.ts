import { apiClient } from "@/lib/api/client";
import type { PaginatedResponse, PaginationParams } from "@/lib/types/common";
import type {
  BlogArticle,
  BlogConfig,
  BlogDestination,
  WebsiteCheck,
  WebsiteForm,
  BlogRun,
  GenerateBlogRequest,
} from "@/lib/types/blog";

export async function getBlogConfig(): Promise<BlogConfig> {
  const { data } = await apiClient.get<BlogConfig>("/blogs/config");
  return data;
}

/**
 * List params; `writer` lists another writer's runs instead of the Article
 * Writer's, and `agent_id` one writer agent's — the original or a clone.
 */
export type BlogRunListParams = PaginationParams & { writer?: string; agent_id?: string };

/** The websites a writer agent can be pointed at. */
export async function getBlogDestinations(): Promise<BlogDestination[]> {
  const { data } = await apiClient.get<BlogDestination[]>("/blogs/destinations");
  return data;
}

/** A website's published forms and templates; no destination is the ring's website. */
export async function getWebsiteForms(destination?: string): Promise<WebsiteForm[]> {
  const { data } = await apiClient.get<WebsiteForm[]>("/blogs/forms", {
    params: { destination: destination || undefined },
  });
  return data;
}

/** Validates a namespace and says whether it is already saved; base URL defaults to this ring's OpsAPI. */
export async function checkWebsite(namespace: string, baseURL?: string): Promise<WebsiteCheck> {
  const { data } = await apiClient.get<WebsiteCheck>("/blogs/destinations/check", {
    params: { namespace, base_url: baseURL || undefined },
  });
  return data;
}

export async function getBlogRuns(
  params: BlogRunListParams = {}
): Promise<PaginatedResponse<BlogRun>> {
  const { data } = await apiClient.get("/blogs/runs", { params });
  return data;
}

export async function getBlogRun(id: string): Promise<BlogRun> {
  const { data } = await apiClient.get<BlogRun>(`/blogs/runs/${id}`);
  return data;
}

/**
 * Starts a run. The server responds 202 with the pending record — generation
 * continues in the background, so poll the run for progress.
 */
export async function generateBlog(
  payload: GenerateBlogRequest
): Promise<BlogRun> {
  const { data } = await apiClient.post<BlogRun>("/blogs/generate", payload);
  return data;
}

/** Files a completed run's articles in the CMS as drafts. */
export async function publishBlogRun(id: string): Promise<BlogRun> {
  const { data } = await apiClient.post<BlogRun>(`/blogs/runs/${id}/publish`);
  return data;
}

/** Files a completed run's articles in the JobShout.com Insights review queue. */
export async function publishBlogRunToInsights(id: string): Promise<BlogRun> {
  const { data } = await apiClient.post<BlogRun>(`/blogs/runs/${id}/publish-insights`);
  return data;
}

/**
 * Takes a JobShout.com Content Writer run live: its CMS drafts become public
 * and its articles are published on jobshout.com. Safe to press again after a
 * partial failure — only what is left is sent.
 */
export async function publishBlogRunLive(id: string): Promise<BlogRun> {
  const { data } = await apiClient.post<BlogRun>(`/blogs/runs/${id}/publish-live`);
  return data;
}

/** Re-runs a failed run's topics on the same run. 202 + poll, like generate. */
export async function retryBlogRun(id: string): Promise<BlogRun> {
  const { data } = await apiClient.post<BlogRun>(`/blogs/runs/${id}/retry`);
  return data;
}

/** Stops a run that is still writing. The run is marked failed so it can be retried or deleted. */
export async function cancelBlogRun(id: string): Promise<BlogRun> {
  const { data } = await apiClient.post<BlogRun>(`/blogs/runs/${id}/cancel`);
  return data;
}

/** Forgets a run and its articles. Drafts already in the CMS are untouched. */
export async function deleteBlogRun(id: string): Promise<void> {
  await apiClient.delete(`/blogs/runs/${id}`);
}

export async function getBlogArticles(runId: string): Promise<BlogArticle[]> {
  const { data } = await apiClient.get<BlogArticle[]>(
    `/blogs/runs/${runId}/articles`
  );
  return data ?? [];
}

export async function getBlogArticle(id: string): Promise<BlogArticle> {
  const { data } = await apiClient.get<BlogArticle>(`/blogs/articles/${id}`);
  return data;
}

/**
 * Redraws an article's in-body figures and cover, and updates its CMS post
 * when it has been filed. Minutes on a busy image service, hence the timeout.
 * A provider/model draws every picture with that image model; empty uses the
 * org's routing.
 */
export type RedrawResult = {
  article: BlogArticle;
  /** Why a figure, the cover or the CMS update did not happen. */
  notes: string[];
  figures_drawn: number;
  cover_redrawn: boolean;
};

export async function redrawBlogArticleImages(
  id: string,
  choice: { provider?: string; model?: string } = {}
): Promise<RedrawResult> {
  const { data } = await apiClient.post<RedrawResult>(
    `/blogs/articles/${id}/redraw-images`,
    { sync_cms: true, provider: choice.provider || undefined, model: choice.model || undefined },
    { timeout: 600_000 }
  );
  return data;
}

/**
 * Sends a stored article to its OpsAPI CMS again, without rewriting it: its
 * post is updated in place, or filed as a new draft when it has none or the
 * CMS deleted it. Usually one CMS call; minutes only when a cover is drawn.
 */
export async function resendBlogArticle(id: string): Promise<BlogArticle> {
  const { data } = await apiClient.post<BlogArticle>(
    `/blogs/articles/${id}/resend`,
    undefined,
    { timeout: 600_000 }
  );
  return data;
}

/**
 * Redraws only the cover, optionally with one image provider/model chosen for
 * this post. An empty provider uses the org's routing and the server default.
 * Also updates the CMS post when it has been filed.
 */
export async function regenerateBlogCover(
  id: string,
  choice: { provider?: string; model?: string } = {}
): Promise<BlogArticle> {
  const { data } = await apiClient.post<BlogArticle>(
    `/blogs/articles/${id}/regenerate-cover`,
    { sync_cms: true, provider: choice.provider || undefined, model: choice.model || undefined },
    { timeout: 600_000 }
  );
  return data;
}
