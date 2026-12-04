"use client";

import * as Tooltip from "@radix-ui/react-tooltip";
import { ExternalLink } from "lucide-react";
import { keyInfo } from "@/lib/config/provider-keys";
import { ACCESS_DIALOG } from "@/lib/strings/ai";
import { cn } from "@/lib/utils/cn";

/** "Get key ↗": the provider's API-key page, in a new tab. Nothing for a provider without one. */
export function GetKeyLink({ provider, className }: { provider: string; className?: string }) {
  const info = keyInfo(provider);
  if (!info.url) return null;
  const tip = ACCESS_DIALOG.getKeyTooltip(info.account);
  return (
    <Tooltip.Provider delayDuration={200}>
      <Tooltip.Root>
        <Tooltip.Trigger asChild>
          <a
            href={info.url}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`${ACCESS_DIALOG.getKey} for ${info.account} (opens in a new tab)`}
            data-testid={`get-key-${provider}`}
            className={cn(
              "inline-flex items-center gap-1 rounded text-xs font-medium text-primary underline-offset-2 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              className
            )}
          >
            {ACCESS_DIALOG.getKey}
            <ExternalLink className="h-3 w-3" aria-hidden />
          </a>
        </Tooltip.Trigger>
        <Tooltip.Portal>
          <Tooltip.Content
            side="top"
            sideOffset={6}
            className="z-[60] max-w-xs rounded-md border border-border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md"
          >
            {tip}
            {info.prefix ? ` · ${ACCESS_DIALOG.keyHint(info.prefix)}` : ""}
            <Tooltip.Arrow className="fill-popover" />
          </Tooltip.Content>
        </Tooltip.Portal>
      </Tooltip.Root>
    </Tooltip.Provider>
  );
}
