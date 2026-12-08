"use client";

import { ShieldCheck } from "lucide-react";
import type { UsageQuery, UsageSummary } from "@/lib/api/usage";
import { useUsageUsers } from "@/lib/hooks/useUsage";
import { formatPick, type Currency } from "@/lib/money";
import { Card, Skeleton } from "./shared";

/**
 * Admins only: who uses the most, and what the platform paid for versus
 * what ran on customers' own API keys.
 */
export function AdminSection({
  query,
  summary,
  currency,
  onPickUser,
}: {
  query: UsageQuery;
  summary?: UsageSummary;
  currency: Currency;
  onPickUser: (userId: string, name: string) => void;
}) {
  const users = useUsageUsers(query, query.scope !== "me");
  if (query.scope === "me") return null;

  return (
    <Card
      title={
        <span className="flex items-center gap-2">
          <ShieldCheck className="h-4 w-4 text-muted-foreground" aria-hidden />
          Admin · {query.scope === "all" ? "all organisations" : "your organisation"}
        </span>
      }
      id="usage-admin"
    >
      {summary?.platform_cost && (
        <div className="mb-4 grid gap-3 sm:grid-cols-2">
          <div className="rounded-lg border border-border p-3">
            <p className="text-xs font-medium text-muted-foreground">Paid by JobShout (platform keys)</p>
            <p className="tabular-nums mt-1 text-xl font-semibold">{formatPick(summary.platform_cost, currency)}</p>
          </div>
          <div className="rounded-lg border border-border p-3">
            <p className="text-xs font-medium text-muted-foreground">Ran on customers&apos; own keys</p>
            <p className="tabular-nums mt-1 text-xl font-semibold">{formatPick(summary.own_key_cost, currency)}</p>
          </div>
        </div>
      )}
      <h3 className="mb-2 text-sm font-semibold">Top users</h3>
      {users.isLoading ? (
        <Skeleton className="h-32 w-full" />
      ) : (users.data ?? []).length === 0 ? (
        <p className="text-sm text-muted-foreground">No usage in this period.</p>
      ) : (
        <div className="-mx-5 overflow-x-auto">
          <table className="w-full text-left text-sm" data-testid="usage-top-users">
            <thead className="border-b border-border text-xs uppercase tracking-wide text-muted-foreground">
              <tr>
                <th scope="col" className="px-5 py-2 font-semibold">User</th>
                <th scope="col" className="px-5 py-2 text-right font-semibold">Actions</th>
                <th scope="col" className="px-5 py-2 text-right font-semibold">AI calls</th>
                <th scope="col" className="px-5 py-2 text-right font-semibold">AI cost</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {(users.data ?? []).map((u) => (
                <tr key={u.user_id ?? "none"}>
                  <td className="px-5 py-2.5">
                    {u.user_id ? (
                      <button
                        type="button"
                        onClick={() => onPickUser(u.user_id as string, u.name || u.email)}
                        className="text-left font-medium hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        title="Show only this user's usage"
                      >
                        {u.name || u.email || "Unknown user"}
                      </button>
                    ) : (
                      <span className="text-muted-foreground">Background work (no user)</span>
                    )}
                    {u.email && u.name && <span className="block text-xs text-muted-foreground">{u.email}</span>}
                  </td>
                  <td className="tabular-nums px-5 py-2.5 text-right">{u.actions.toLocaleString("en-GB")}</td>
                  <td className="tabular-nums px-5 py-2.5 text-right">{u.ai_calls.toLocaleString("en-GB")}</td>
                  <td className="tabular-nums px-5 py-2.5 text-right font-medium">{formatPick(u.cost, currency)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
