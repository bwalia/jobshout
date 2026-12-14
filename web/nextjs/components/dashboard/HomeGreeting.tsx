import Link from "next/link";
import { Check } from "lucide-react";

function greeting(): string {
  const h = new Date().getHours();
  if (h < 12) return "Good morning";
  if (h < 18) return "Good afternoon";
  return "Good evening";
}

/** "Good evening, Sam", today's date with who is working, and the job pills. */
export function HomeGreeting({
  firstName,
  working,
  idle,
  running,
  completed,
}: {
  firstName?: string;
  working?: number;
  idle?: number;
  /** Your jobs running or queued: the same number as the Jobs menu badge. */
  running?: number;
  completed?: number;
}) {
  const date = new Date().toLocaleDateString(undefined, {
    weekday: "long",
    month: "long",
    day: "numeric",
  });
  return (
    <div className="flex flex-wrap items-end justify-between gap-4">
      <div className="min-w-0">
        <h1 className="font-display text-[1.75rem] font-semibold leading-tight tracking-[-0.02em] sm:text-[2.125rem]">
          {greeting()}
          {firstName ? `, ${firstName}` : ""}
        </h1>
        <p className="mt-1 text-sm text-muted-foreground">
          {date}
          {working !== undefined && idle !== undefined && (
            <>
              {" · "}
              {working} agent{working === 1 ? "" : "s"} working, {idle} idle
            </>
          )}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {running !== undefined && (
          <Link
            href="/panel/tasks?status=running"
            className="inline-flex min-h-9 items-center gap-1.5 rounded-full bg-progress-pill px-3 text-sm font-semibold text-progress-pill-foreground hover:opacity-90"
          >
            <span aria-hidden className="h-2 w-2 rounded-full bg-progress" />
            {running.toLocaleString()} running
          </Link>
        )}
        {completed !== undefined && (
          <Link
            href="/panel/tasks?status=completed"
            className="inline-flex min-h-9 items-center gap-1.5 rounded-full bg-done-pill px-3 text-sm font-semibold text-done-pill-foreground hover:opacity-90"
          >
            <Check className="h-3.5 w-3.5" aria-hidden />
            {completed.toLocaleString()} completed
          </Link>
        )}
      </div>
    </div>
  );
}
