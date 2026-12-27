"use client";

import { Suspense } from "react";
import { notFound, useParams } from "next/navigation";
import { DashboardPanel } from "@/components/panels/DashboardPanel";
import { ThroughputCard } from "@/components/dashboard/ThroughputCard";
import { ProjectsPanel } from "@/components/panels/ProjectsPanel";
import { JobsView } from "@/components/jobs/JobsView";
import { RunsView } from "@/components/runs/RunsView";
import { PhonePanel } from "@/components/phone/PhonePanel";
import { UsagePanel } from "@/components/panels/UsagePanel";
import { LegacyTaskRedirect } from "@/components/tasks/LegacyTaskRedirect";
import { ArtifactsPanel } from "@/components/panels/ArtifactsPanel";
import { PluginsSkillsPanel } from "@/components/panels/PluginsSkillsPanel";
import { SecurityTesterPanel } from "@/components/panels/SecurityTesterPanel";
import { PanelRedirect } from "@/components/layout/PanelRedirect";
import { PANELS, type PanelId } from "@/lib/panels";

import SchedulerPage from "@/app/(app)/scheduler/page";
import SprintsPage from "@/app/(app)/sprints/page";
import SessionsPage from "@/app/(app)/sessions/page";
import WorkflowsPage from "@/app/(app)/workflows/page";
import OrgBuilderPage from "@/app/(app)/org-builder/page";
import MarketplacePage from "@/app/(app)/marketplace/page";
import LLMProvidersPage from "@/app/(app)/llm-providers/page";
import SettingsPage from "@/app/(app)/settings/page";

const VALID = new Set(
  PANELS.map((p) => p.id).filter((id): id is Exclude<PanelId, "chat"> => id !== "chat")
);

export default function PanelPage() {
  const params = useParams<{ panel: string }>();
  const panel = params.panel;

  // An empty slug is the client hook hydrating, not a missing page. notFound()
  // here is sticky and is what made /panel/artifacts flash a 404 locally.
  if (!panel) {
    return (
      <div className="flex h-40 items-center justify-center text-sm text-muted-foreground">
        Loading…
      </div>
    );
  }
  if (!VALID.has(panel as Exclude<PanelId, "chat">)) notFound();

  return (
    <Suspense
      fallback={
        <div className="flex h-40 items-center justify-center text-sm text-muted-foreground">
          Loading…
        </div>
      }
    >
      <PanelBody panel={panel as Exclude<PanelId, "chat">} />
    </Suspense>
  );
}

function PanelBody({ panel }: { panel: Exclude<PanelId, "chat"> }) {
  switch (panel) {
    case "dashboard":
      return <DashboardPanel />;
    case "projects":
      return <ProjectsPanel />;
    case "tasks":
      return (
        <div className="flex h-full min-h-0 flex-col">
          <div className="px-4 pt-5 sm:px-6">
            <h1 className="text-2xl">Jobs</h1>
            <p className="text-sm text-muted-foreground">
              Everything you&apos;ve started in JobShout, live: agents, videos, articles and more. Pause, stop, retry
              or delete any of it. Project tasks are on the board under Projects.
            </p>
          </div>
          <div className="min-h-0 flex-1">
            <JobsView />
          </div>
        </div>
      );
    case "runs":
      return (
        <div className="flex h-full min-h-0 flex-col">
          <div className="px-6 pt-5">
            <h1 className="text-2xl">Runs</h1>
            <p className="text-sm text-muted-foreground">
              Results and test runs across every task. Open a run to see output, cost, and the debug
              trace — or retry a failure from here.
            </p>
            <ThroughputCard className="mb-1 mt-4" height={170} />
          </div>
          <div className="min-h-0 flex-1">
            <RunsView />
          </div>
        </div>
      );
    case "phone":
      return (
        <div className="p-6">
          <PhonePanel />
        </div>
      );
    case "usage":
      return <UsagePanel />;
    case "task-board":
      return <LegacyTaskRedirect from="task-board" />;
    case "task-manager":
      return <LegacyTaskRedirect from="task-manager" />;
    case "agents":
      // /panel/agents is its own static route; this only satisfies the type.
      return null;
    case "security-tester":
      return (
        <div className="p-6">
          <SecurityTesterPanel />
        </div>
      );
    case "artifacts":
      return <ArtifactsPanel />;
    case "scheduler":
      return (
        <div className="p-6">
          <SchedulerPage />
        </div>
      );
    case "sprints":
      return (
        <div className="p-6">
          <SprintsPage />
        </div>
      );
    case "sessions":
      return (
        <div className="p-6">
          <SessionsPage />
        </div>
      );
    case "workflows":
      return (
        <div className="p-6">
          <WorkflowsPage />
        </div>
      );
    case "org-builder":
      return (
        <div className="h-full min-h-0 p-6">
          <OrgBuilderPage />
        </div>
      );
    case "marketplace":
      return (
        <div className="p-6">
          <MarketplacePage />
        </div>
      );
    case "plugins-skills":
      return <PluginsSkillsPanel />;
    case "llm-providers":
      return (
        <div className="p-6">
          <LLMProvidersPage />
        </div>
      );
    case "llm-benchmarks":
      // Benchmarks is a tab of Models & providers now.
      return <PanelRedirect to="/panel/llm-providers?tab=benchmarks" />;
    case "settings":
      return (
        <div className="p-6">
          <SettingsPage />
        </div>
      );
    default:
      notFound();
  }
}
