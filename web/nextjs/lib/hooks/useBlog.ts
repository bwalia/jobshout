"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  getBlogArticles,
  getBlogConfig,
  getBlogRun,
  getBlogRuns,
  publishBlogRun,
  publishBlogRunToInsights,
  publishBlogRunLive,
  type BlogRunListParams,
  retryBlogRun,
  cancelBlogRun,
  deleteBlogRun,
} from "@/lib/api/blog";
import { apiErrorMessage } from "@/lib/api/client";
import { launchAgent, type LaunchResult } from "@/lib/agents/launch";
import { taskKeys } from "@/lib/hooks/useTasks";

export const blogKeys = {
  all: ["blogs"] as const,
  config: () => [...blogKeys.all, "config"] as const,
  lists: () => [...blogKeys.all, "list"] as const,
  list: (params: BlogRunListParams) => [...blogKeys.lists(), params] as const,
  details: () => [...blogKeys.all, "detail"] as const,
  detail: (id: string) => [...blogKeys.details(), id] as const,
  articles: (runId: string) => [...blogKeys.all, "articles", runId] as const,
};

/** Whether the CMS connection is configured on this deployment. */
export function useBlogConfig() {
  return useQuery({
    queryKey: blogKeys.config(),
    queryFn: getBlogConfig,
    // Deployment-level configuration; it will not change while the tab is open.
    staleTime: Infinity,
  });
}

/**
 * The run list, polled while any run is still working so the list reflects
 * progress without the user refreshing.
 */
export function useBlogRuns(params: BlogRunListParams = {}) {
  return useQuery({
    queryKey: blogKeys.list(params),
    queryFn: () => getBlogRuns(params),
    refetchInterval: (query) => {
      const runs = query.state.data?.data;
      const hasActive = runs?.some(
        (r: { status: string }) => r.status === "running" || r.status === "pending"
      );
      return hasActive ? 2000 : false;
    },
  });
}

/** A single run, polled while it is in flight so the step trace advances live. */
export function useBlogRun(id: string) {
  return useQuery({
    queryKey: blogKeys.detail(id),
    queryFn: () => getBlogRun(id),
    enabled: Boolean(id),
    refetchInterval: (query) => {
      const status = query.state.data?.status;
      return status === "running" || status === "pending" ? 2000 : false;
    },
  });
}

/**
 * Article bodies for a run. Fetched while writing once any row exists, and
 * after a failed/partial run so work that did land is still readable.
 */
export function useBlogArticles(runId: string, enabled = true, poll = false) {
  return useQuery({
    queryKey: blogKeys.articles(runId),
    queryFn: () => getBlogArticles(runId),
    enabled: Boolean(runId) && enabled,
    refetchInterval: poll ? 2000 : false,
  });
}

/** One writer launch: a board task plus its run, like New task / Run task. */
export interface WriterLaunch {
  agentId: string;
  projectId: string;
  values: Record<string, string>;
}

/**
 * Starts writer runs through POST /tasks/launch, one board task per launch, so
 * they show on the Tasks board as well as in Outputs. Launches go one at a
 * time: if one fails, the ones before it have started and are reported.
 */
export function useLaunchWriter() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (launches: WriterLaunch[]) => {
      const results: LaunchResult[] = [];
      for (const l of launches) {
        try {
          results.push(
            await launchAgent({
              agent: { id: l.agentId },
              projectId: l.projectId,
              values: l.values,
            })
          );
        } catch (e) {
          if (results.length === 0) throw e;
          toast.error(
            `${results.length} of ${launches.length} started. ${apiErrorMessage(e, "The rest failed to start")}`
          );
          break;
        }
      }
      return results;
    },
    onSuccess: (results) => {
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      qc.invalidateQueries({ queryKey: taskKeys.all });
      toast.success(
        results.length === 1
          ? "Started, and added to Tasks"
          : `${results.length} articles started, each a task on Tasks`
      );
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Failed to start generation")),
  });
}

export function usePublishBlogRun() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => publishBlogRun(id),
    onSuccess: (_, id) => {
      qc.invalidateQueries({ queryKey: blogKeys.detail(id) });
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      toast.success("Filed in the CMS as a draft");
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Failed to publish")),
  });
}

export function usePublishBlogRunToInsights() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => publishBlogRunToInsights(id),
    onSuccess: (_, id) => {
      qc.invalidateQueries({ queryKey: blogKeys.detail(id) });
      qc.invalidateQueries({ queryKey: blogKeys.articles(id) });
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      toast.success("Filed in Insights for editor review");
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Failed to send to Insights")),
  });
}

/** Publishes a Content Writer run live: CMS post public + jobshout.com. */
export function usePublishBlogRunLive() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => publishBlogRunLive(id),
    onSuccess: (_run, id) => {
      qc.invalidateQueries({ queryKey: blogKeys.detail(id) });
      qc.invalidateQueries({ queryKey: blogKeys.articles(id) });
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      toast.success("Published on jobshout.com");
    },
    onError: (err) => toast.error(apiErrorMessage(err, "Could not publish live")),
  });
}

export function useRetryBlogRun() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => retryBlogRun(id),
    onSuccess: (_, id) => {
      qc.invalidateQueries({ queryKey: blogKeys.detail(id) });
      qc.invalidateQueries({ queryKey: blogKeys.articles(id) });
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      toast.success("Article Writer is trying again");
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Failed to retry")),
  });
}

export function useCancelBlogRun() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => cancelBlogRun(id),
    onSuccess: (_, id) => {
      qc.invalidateQueries({ queryKey: blogKeys.detail(id) });
      qc.invalidateQueries({ queryKey: blogKeys.articles(id) });
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      toast.success("Run cancelled");
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Failed to cancel")),
  });
}

export function useDeleteBlogRun() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => deleteBlogRun(id),
    onSuccess: (_data, id) => {
      qc.removeQueries({ queryKey: blogKeys.detail(id) });
      qc.removeQueries({ queryKey: blogKeys.articles(id) });
      qc.invalidateQueries({ queryKey: blogKeys.lists() });
      toast.success("Run deleted");
    },
    onError: (e) => toast.error(apiErrorMessage(e, "Failed to delete")),
  });
}
