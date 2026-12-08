"use client";

import { useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { Check, ChevronDown, Cpu, Info } from "lucide-react";
import { toast } from "sonner";

import type { AgentModels, AgentStep, ModelChoice } from "@/lib/api/agent-cost";
import { friendlyModel, priceInWords } from "@/lib/agent-cost/format";
import { useUpdateAgent } from "@/lib/hooks/useAgents";
import { agentCostKeys } from "@/lib/hooks/useAgentCost";
import { formatPick, type Currency } from "@/lib/money";
import { providerLabel } from "@/lib/usage/format";
import { cn } from "@/lib/utils/cn";
import { useQueryClient } from "@tanstack/react-query";
import { ProviderMark } from "./parts";
import { Skeleton } from "@/components/usage/shared";

/**
 * "Powered by": a chip per step ("Script: GPT-5.4 mini · OpenAI"), each
 * with an ⓘ that says in plain words what the model does and what it costs.
 * On a phone the chips fold into one ("3 AI models") that opens the list.
 */
export function PoweredBy({
  data,
  loading,
  currency,
}: {
  data: AgentModels | undefined;
  loading: boolean;
  currency: Currency;
}) {
  if (loading && !data) {
    return (
      <div className="flex gap-2" aria-busy="true" aria-label="Loading the agent's models">
        <Skeleton className="h-7 w-40 rounded-full" />
        <Skeleton className="h-7 w-32 rounded-full" />
      </div>
    );
  }
  const steps = (data?.steps ?? []).filter((s) => !s.off);
  if (!data || steps.length === 0) {
    return (
      <p className="inline-flex items-center gap-1.5 text-xs text-muted-foreground" data-testid="powered-by-none">
        <Cpu className="h-3.5 w-3.5" aria-hidden />
        No AI models: this agent works with rules and your connected services, at no AI cost.
      </p>
    );
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5" data-testid="powered-by">
      <span className="text-xs font-medium text-muted-foreground">Powered by</span>
      {/* Full chips from a small tablet up; one folded chip on a phone. */}
      <ul className="hidden flex-wrap items-center gap-1.5 sm:flex" aria-label="AI models this agent uses">
        {steps.map((s) => (
          <li key={s.key}>
            <StepChip step={s} data={data} currency={currency} showLabel={steps.length > 1} />
          </li>
        ))}
      </ul>
      <div className="sm:hidden">
        <AllStepsChip steps={steps} data={data} currency={currency} />
      </div>
      {data.choices && data.choices.length > 0 && <ModelPicker data={data} currency={currency} />}
    </div>
  );
}

function StepChip({ step, data, currency, showLabel }: { step: AgentStep; data: AgentModels; currency: Currency; showLabel: boolean }) {
  const name = friendlyModel(step.model, step.provider, step.service);
  const provider = step.service ? "" : providerLabel(step.provider);
  return (
    <Popover.Root>
      <span className="inline-flex items-center gap-1.5 rounded-full border border-border bg-muted/50 py-0.5 pl-1.5 pr-1 text-xs">
        {step.service ? <Cpu className="h-3.5 w-3.5 text-muted-foreground" aria-hidden /> : <ProviderMark provider={step.provider} />}
        <span className="min-w-0 truncate">
          {showLabel && <span className="text-muted-foreground">{step.label}: </span>}
          <span className="font-medium text-foreground">{name}</span>
          {provider && <span className="text-muted-foreground"> · {provider}</span>}
        </span>
        <Popover.Trigger
          className="rounded-full p-0.5 text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          aria-label={`About ${step.label}: ${name}`}
        >
          <Info className="h-3.5 w-3.5" aria-hidden />
        </Popover.Trigger>
      </span>
      <Popover.Portal>
        <Popover.Content
          sideOffset={6}
          align="start"
          className="z-50 w-72 rounded-lg border border-border bg-popover p-3 text-sm text-popover-foreground shadow-md"
        >
          <StepDetails step={step} data={data} currency={currency} />
          <Popover.Arrow className="fill-border" />
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

function StepDetails({ step, data, currency }: { step: AgentStep; data: AgentModels; currency: Currency }) {
  return (
    <div className="space-y-1">
      <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">{step.label}</p>
      <p className="flex items-center gap-1.5 font-medium">
        {!step.service && <ProviderMark provider={step.provider} />}
        {friendlyModel(step.model, step.provider, step.service)}
        {!step.service && <span className="font-normal text-muted-foreground">· {providerLabel(step.provider)}</span>}
      </p>
      <p className="text-muted-foreground">{step.does}</p>
      <p className="text-xs">
        {priceInWords(step.price, step.kind, currency, data.fx_usd_gbp, { service: step.service, showCost: data.show_cost })}
      </p>
    </div>
  );
}

function AllStepsChip({ steps, data, currency }: { steps: AgentStep[]; data: AgentModels; currency: Currency }) {
  const first = steps[0];
  return (
    <Popover.Root>
      <Popover.Trigger
        className="inline-flex items-center gap-1.5 rounded-full border border-border bg-muted/50 px-2 py-0.5 text-xs font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        aria-label={`AI models this agent uses: ${steps.length}`}
      >
        {first.service ? <Cpu className="h-3.5 w-3.5" aria-hidden /> : <ProviderMark provider={first.provider} />}
        {steps.length === 1 ? friendlyModel(first.model, first.provider, first.service) : `${steps.length} AI models`}
        <Info className="h-3.5 w-3.5 text-muted-foreground" aria-hidden />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          sideOffset={6}
          align="start"
          className="z-50 w-[calc(100vw-2rem)] max-w-sm space-y-3 rounded-lg border border-border bg-popover p-3 text-sm text-popover-foreground shadow-md"
        >
          {steps.map((s) => (
            <StepDetails key={s.key} step={s} data={data} currency={currency} />
          ))}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

const TIER_ORDER = ["fast", "balanced", "frontier", "self_hosted", ""];

/**
 * Switch the agent's own model, comparing what a typical run costs on each:
 * "Fast & cheap", "Balanced", "Best quality". Saved on the agent, so every
 * run after uses it.
 */
function ModelPicker({ data, currency }: { data: AgentModels; currency: Currency }) {
  const [open, setOpen] = useState(false);
  const update = useUpdateAgent();
  const qc = useQueryClient();
  const choices = [...(data.choices ?? [])].sort(
    (a, b) => TIER_ORDER.indexOf(a.tier) - TIER_ORDER.indexOf(b.tier)
  );
  const current = choices.find((c) => c.current);

  function choose(c: ModelChoice) {
    setOpen(false);
    update.mutate(
      { id: data.agent_id, payload: { model_provider: c.provider, model_name: c.model } },
      {
        onSuccess: () => {
          toast.success(`${data.agent_name} now runs on ${friendlyModel(c.model, c.provider)}`);
          void qc.invalidateQueries({ queryKey: agentCostKeys.all });
        },
        onError: () => toast.error("Couldn't change the model"),
      }
    );
  }

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        className="inline-flex items-center gap-1 rounded-full border border-primary/30 bg-primary/5 px-2 py-0.5 text-xs font-medium text-primary hover:bg-primary/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        aria-label="Choose the model this agent runs on"
        data-testid="model-picker"
      >
        {current?.label || "Choose model"}
        <ChevronDown className="h-3 w-3" aria-hidden />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          sideOffset={6}
          align="start"
          className="z-50 max-h-80 w-[calc(100vw-2rem)] max-w-sm overflow-y-auto rounded-lg border border-border bg-popover p-1 text-sm text-popover-foreground shadow-md"
        >
          <p className="px-2 py-1.5 text-xs text-muted-foreground">Cost is for a typical run of this agent.</p>
          <ul role="listbox" aria-label="Models">
            {choices.map((c) => (
              <li key={`${c.provider}/${c.model}`}>
                <button
                  type="button"
                  role="option"
                  aria-selected={c.current}
                  disabled={update.isPending}
                  onClick={() => choose(c)}
                  className={cn(
                    "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-muted focus-visible:bg-muted focus-visible:outline-none",
                    c.current && "bg-muted/60"
                  )}
                >
                  <ProviderMark provider={c.provider} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium">{friendlyModel(c.model, c.provider)}</span>
                    <span className="block text-xs text-muted-foreground">
                      {c.label || providerLabel(c.provider)}
                    </span>
                  </span>
                  <span className="shrink-0 text-xs tabular-nums text-muted-foreground">
                    {c.price.self_hosted ? "Free" : data.show_cost ? `~${formatPick(c.typical_run_cost, currency)}` : ""}
                  </span>
                  {c.current && <Check className="h-3.5 w-3.5 text-primary" aria-label="Current" />}
                </button>
              </li>
            ))}
          </ul>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
