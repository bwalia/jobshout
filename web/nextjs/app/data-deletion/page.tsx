import type { Metadata } from "next";
import Link from "next/link";

export const metadata: Metadata = {
  title: "Delete your data · JobShout",
  description: "How to remove JobShout from Facebook and delete the data JobShout holds about you.",
};

const PRIVACY_EMAIL = "privacy@workstation.co.uk";
const PRIVACY_POLICY = "https://www.workstation.co.uk/en/privacy-policy";

/**
 * Public. The "User data deletion" URL on JobShout's Meta (Facebook Login)
 * app points here, as Meta requires for apps that sign people in.
 */
export default function DataDeletionPage() {
  const mailto = `mailto:${PRIVACY_EMAIL}?subject=${encodeURIComponent("Delete my JobShout account")}`;
  return (
    <main className="mx-auto min-h-screen max-w-3xl bg-background px-6 py-10 text-foreground">
      <Link href="/" className="text-sm font-medium text-primary hover:underline">
        ← JobShout
      </Link>
      <h1 className="mt-4 text-3xl font-bold tracking-tight">Delete your data</h1>
      <p className="mt-2 text-muted-foreground">
        How to disconnect a sign-in provider such as Facebook, and how to have JobShout delete your data.
      </p>

      <section className="mt-8 space-y-3">
        <h2 className="text-xl font-semibold">What JobShout keeps when you sign in with Facebook</h2>
        <p>
          Only what is needed to sign you in: the ID Facebook gives JobShout for you, your name, your email
          address and, if you have one, your profile picture. JobShout does not post to Facebook or read your
          friends, posts or messages through this sign-in.
        </p>
      </section>

      <section className="mt-8 space-y-3">
        <h2 className="text-xl font-semibold">1. Remove JobShout from Facebook</h2>
        <p>This stops Facebook sharing anything further with JobShout.</p>
        <ol className="list-decimal space-y-1 pl-6">
          <li>On Facebook, open <strong>Settings &amp; privacy → Settings</strong>.</li>
          <li>
            Go to <strong>Apps and websites</strong> (under <em>Your activity</em> or <em>Security</em>).
          </li>
          <li>
            Find <strong>JobShout</strong>, select <strong>Remove</strong>, and confirm.
          </li>
        </ol>
      </section>

      <section className="mt-8 space-y-3">
        <h2 className="text-xl font-semibold">2. Ask JobShout to delete your account and data</h2>
        <p>
          Email{" "}
          <a href={mailto} className="font-medium text-primary hover:underline">
            {PRIVACY_EMAIL}
          </a>{" "}
          from the address you use with JobShout, with the subject <strong>Delete my JobShout account</strong>.
          We will confirm the request and then delete your account and the sign-in data above, and tell you when
          it is done.
        </p>
        <p className="text-sm text-muted-foreground">
          Work your organisation stores in its JobShout workspace belongs to that organisation; we will tell you
          what, if anything, has to stay with them.
        </p>
      </section>

      <p className="mt-10 text-sm text-muted-foreground">
        More detail is in the{" "}
        <a href={PRIVACY_POLICY} className="text-primary hover:underline">
          privacy policy
        </a>
        .
      </p>
    </main>
  );
}
