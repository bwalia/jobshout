import Link from "next/link";
import { VideoOff } from "lucide-react";

/** An unknown share link, or one its owner turned off. */
export default function SharedVideoNotFound() {
  return (
    <main className="flex min-h-screen items-center justify-center bg-background px-4 text-foreground">
      <div className="max-w-md space-y-4 text-center">
        <VideoOff className="mx-auto h-10 w-10 text-muted-foreground" aria-hidden />
        <h1 className="font-display text-2xl font-semibold">This video isn&apos;t available</h1>
        <p className="text-sm text-muted-foreground">
          The link may be mistyped, or the person who shared it has turned it off. Ask them for a new link.
        </p>
        <div className="flex flex-wrap justify-center gap-2">
          <Link
            href="/"
            className="inline-flex min-h-11 items-center rounded-md border border-border bg-card px-5 text-sm font-semibold hover:bg-secondary"
          >
            Go to JobShout
          </Link>
          <Link
            href="/signup"
            className="inline-flex min-h-11 items-center rounded-md bg-primary px-5 text-sm font-semibold text-primary-foreground hover:bg-primary/90"
          >
            Make your own video
          </Link>
        </div>
      </div>
    </main>
  );
}
