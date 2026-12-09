import Link from "next/link";

// Shown on every page until launch. JobShout is in beta: still being tested
// and not yet for sale. Delete this component and its two call sites
// (AppShell, the auth layout) when sales open.
export function BetaBanner() {
  return (
    <aside
      aria-label="Beta notice"
      className="flex min-h-7 shrink-0 items-center justify-center gap-3 bg-banner px-4 py-1 text-center text-[0.75rem] leading-4 text-banner-foreground"
    >
      <span>
        <strong className="font-semibold">Beta</strong> — JobShout is still being tested.
      </span>
      <Link href="/help" className="font-semibold underline underline-offset-2 hover:no-underline">
        What&apos;s new
      </Link>
    </aside>
  );
}
