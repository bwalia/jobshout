import type { Metadata } from "next";
import Link from "next/link";
import { CHANGELOG } from "@/lib/changelog";

export const metadata: Metadata = {
  title: "What's new · JobShout",
  description: "Recent changes to JobShout.",
};

const fmt = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });

/** Public: the Beta banner links here from the sign-in pages as well as the app. */
export default function ChangelogPage() {
  return (
    <main className="mx-auto min-h-screen max-w-3xl bg-background px-6 py-10">
      <Link href="/panel/dashboard" className="text-sm font-medium text-primary hover:underline">
        ← Back to JobShout
      </Link>
      <h1 className="mt-4 text-3xl font-bold tracking-tight">What&apos;s new</h1>
      <p className="mt-2 text-muted-foreground">
        JobShout is in beta. Here is what has changed recently.
      </p>
      <ol className="mt-8 space-y-8">
        {CHANGELOG.map((e) => (
          <li key={e.date + e.title} className="border-l-2 border-border pl-5">
            <time dateTime={e.date} className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
              {fmt.format(new Date(e.date))}
            </time>
            <h2 className="mt-1 text-lg font-semibold">{e.title}</h2>
            <ul className="mt-2 list-disc space-y-1 pl-5 text-sm text-foreground">
              {e.items.map((it) => (
                <li key={it}>{it}</li>
              ))}
            </ul>
          </li>
        ))}
      </ol>
      <p className="mt-10 text-sm text-muted-foreground">
        Questions? See <Link href="/help" className="text-primary hover:underline">Help</Link>.
      </p>
    </main>
  );
}
