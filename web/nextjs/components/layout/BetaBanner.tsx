import Link from "next/link";

// Shown on every page until launch. JobShout is in beta: still being tested
// and not yet for sale. Delete this component and its two call sites
// (AppShell, the auth layout) when sales open.
//
// The auth pages use the "auth" tone: a taller, warmer strip with a BETA
// pill, matching their fixed light palette.
export function BetaBanner({ tone = "app" }: { tone?: "app" | "auth" }) {
  if (tone === "auth") {
    return (
      <aside
        aria-label="Beta notice"
        className="flex min-h-9 shrink-0 flex-wrap items-center justify-center gap-x-2.5 gap-y-1 border-b border-[#f0e2b8] bg-[#fff8e6] px-4 py-1.5 text-center text-[13px] leading-5 text-[#6b5418]"
      >
        <span className="rounded-full bg-[#16213a] px-2 py-0.5 text-[10.5px] font-bold leading-4 tracking-[.08em] text-white">
          BETA
        </span>
        <span>JobShout is still being tested — launching soon.</span>
        <Link
          href="/changelog"
          className="rounded-sm font-bold underline underline-offset-2 hover:no-underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#2a3f8a]"
        >
          What&apos;s new →
        </Link>
      </aside>
    );
  }

  return (
    <aside
      aria-label="Beta notice"
      className="flex min-h-7 shrink-0 items-center justify-center gap-3 bg-banner px-4 py-1 text-center text-[0.75rem] leading-4 text-banner-foreground"
    >
      <span>
        <strong className="font-semibold">Beta</strong> — JobShout is still being tested.
      </span>
      <Link href="/changelog" className="font-semibold underline underline-offset-2 hover:no-underline">
        What&apos;s new
      </Link>
    </aside>
  );
}
