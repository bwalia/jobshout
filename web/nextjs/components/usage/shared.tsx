"use client";

import type { ReactNode } from "react";
import {
  Bot,
  Boxes,
  BriefcaseBusiness,
  CalendarClock,
  CircleDollarSign,
  Clapperboard,
  FileText,
  FolderKanban,
  GraduationCap,
  Image as ImageIcon,
  KeyRound,
  Landmark,
  ListChecks,
  Mail,
  Megaphone,
  MessageSquare,
  Plug,
  Search,
  Settings,
  Share2,
  ShieldCheck,
  Sparkles,
  UserRound,
  Workflow,
  type LucideIcon,
} from "lucide-react";
import { cn } from "@/lib/utils/cn";
import { isSelfHostedProvider, providerLabel } from "@/lib/usage/format";

/** Icon for a feature name as the server labels it ("Video Producer"). */
const FEATURE_ICONS: Record<string, LucideIcon> = {
  Agents: Bot,
  "Video Producer": Clapperboard,
  Tasks: ListChecks,
  Chat: MessageSquare,
  "Article Writer": FileText,
  Images: ImageIcon,
  Workflows: Workflow,
  Schedules: CalendarClock,
  Research: Search,
  Mail: Mail,
  "Marketing Email": Megaphone,
  "Social Media": Share2,
  Career: BriefcaseBusiness,
  Security: ShieldCheck,
  Courses: GraduationCap,
  Projects: FolderKanban,
  Integrations: Plug,
  Account: UserRound,
  Billing: CircleDollarSign,
  Settings: Settings,
  Finance: Landmark,
  "API keys": KeyRound,
};

export function featureIcon(feature: string): LucideIcon {
  return FEATURE_ICONS[feature] ?? Boxes;
}

export function FeatureLabel({ feature, className }: { feature: string; className?: string }) {
  const Icon = featureIcon(feature);
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-1.5", className)}>
      <Icon className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
      <span className="truncate">{feature || "Other"}</span>
    </span>
  );
}

/** Model colours: theme tokens, so they follow light and dark mode. */
export const SERIES_COLORS = [
  "hsl(var(--primary))",
  "hsl(var(--gold))",
  "hsl(var(--status-review))",
  "hsl(var(--status-done))",
  "hsl(var(--signal-warn))",
  "hsl(var(--status-progress))",
  "hsl(var(--destructive))",
  "hsl(var(--muted-foreground))",
];

export function seriesColor(i: number): string {
  return SERIES_COLORS[i % SERIES_COLORS.length];
}

export function Card({
  title,
  id,
  action,
  children,
  className,
}: {
  title?: ReactNode;
  id?: string;
  action?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <section aria-labelledby={title && id ? id : undefined} className={cn("rounded-xl border border-border bg-card p-5", className)}>
      {(title || action) && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          {title && (
            <h2 id={id} className="text-base font-semibold">
              {title}
            </h2>
          )}
          {action}
        </div>
      )}
      {children}
    </section>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={cn("animate-pulse rounded bg-muted", className)} />;
}

const STATUS_STYLE: Record<string, string> = {
  success: "bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-300",
  failed: "bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-300",
  cancelled: "bg-secondary text-muted-foreground",
  running: "bg-sky-100 text-sky-800 dark:bg-sky-900/40 dark:text-sky-300",
};

const STATUS_LABEL: Record<string, string> = {
  success: "Success",
  failed: "Failed",
  cancelled: "Cancelled",
  running: "Running",
};

export function StatusBadge({ status }: { status: string }) {
  return (
    <span
      className={cn(
        "inline-flex items-center rounded-full px-2 py-0.5 text-xs font-semibold",
        STATUS_STYLE[status] ?? "bg-secondary text-muted-foreground"
      )}
    >
      {STATUS_LABEL[status] ?? status}
    </span>
  );
}

/** A provider's name as a small badge ("OpenAI", "Self-hosted"). */
export function ProviderBadge({ provider }: { provider: string }) {
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-md border px-1.5 py-0.5 text-[11px] font-semibold",
        isSelfHostedProvider(provider) ? "border-border text-muted-foreground" : "border-primary/30 bg-accent text-accent-foreground"
      )}
    >
      {isSelfHostedProvider(provider) ? <Sparkles className="h-3 w-3" aria-hidden /> : null}
      {providerLabel(provider)}
    </span>
  );
}

export function EmptyState({
  title,
  body,
  action,
  icon: Icon = Boxes,
}: {
  title: string;
  body?: string;
  action?: ReactNode;
  icon?: LucideIcon;
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border px-6 py-12 text-center">
      <Icon className="h-8 w-8 text-muted-foreground" aria-hidden />
      <div>
        <p className="text-base font-semibold">{title}</p>
        {body && <p className="mt-1 text-sm text-muted-foreground">{body}</p>}
      </div>
      {action}
    </div>
  );
}

/** Accessible select styled like the app's inputs. */
export function SelectField({
  label,
  value,
  onChange,
  options,
  allLabel,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
  allLabel: string;
}) {
  return (
    <label className="flex min-w-0 flex-col gap-1 text-xs font-medium text-muted-foreground">
      {label}
      <select
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-9 min-w-[9rem] rounded-md border border-input bg-background px-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
      >
        <option value="">{allLabel}</option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </label>
  );
}
