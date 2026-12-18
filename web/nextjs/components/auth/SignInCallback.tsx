"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import {
  COOKIE_TICKET_PROVIDERS,
  completeSignIn,
  SignInCompleteError,
  signInProviderLabel,
  type SignInProvider,
} from "@/lib/auth/auth";
import { useAuthStore } from "@/lib/store/auth-store";

/**
 * The page a redirect sign-in lands on. The API left a one-time ticket (in
 * ?ticket=, or for cookie-ticket providers in an HttpOnly cookie), which this
 * swaps for tokens before opening chat.
 */
export function SignInCallback({ provider }: { provider: SignInProvider }) {
  const router = useRouter();
  const setUser = useAuthStore((s) => s.setUser);
  const [error, setError] = useState<string | null>(null);
  const label = signInProviderLabel(provider);

  useEffect(() => {
    const ticket = new URLSearchParams(window.location.search).get("ticket");
    if (!ticket && !COOKIE_TICKET_PROVIDERS.includes(provider)) {
      router.replace(`/login?error=missing_code&provider=${provider}`);
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const data = await completeSignIn(provider, ticket);
        if (cancelled) return;
        setUser(data.user);
        router.replace("/chat");
      } catch (err) {
        if (cancelled) return;
        if (err instanceof SignInCompleteError && err.code === "expired") {
          router.replace(`/login?error=invalid_state&provider=${provider}`);
          return;
        }
        setError(
          err instanceof SignInCompleteError
            ? err.message
            : `${label} sign-in could not be completed. Try again.`
        );
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [router, setUser, provider, label]);

  return (
    <div className="space-y-4 text-center">
      <h1 className="font-display text-2xl font-bold tracking-tight text-[#16213a]">
        Signing you in
      </h1>
      {error ? (
        <div className="space-y-3">
          <p className="rounded-xl border border-[#f1c4c4] bg-[#fdf2f2] px-4 py-3 text-sm text-[#9b1c1c]">
            {error}
          </p>
          <a
            href="/login"
            className="inline-flex text-sm font-semibold text-[#2a3f8a] hover:underline"
          >
            Back to sign in
          </a>
        </div>
      ) : (
        <div className="flex flex-col items-center gap-3">
          <div className="h-8 w-8 animate-spin rounded-full border-2 border-[#16213a] border-t-transparent" />
          <p className="text-sm text-[#5b6475]">Finishing {label} sign-in…</p>
        </div>
      )}
    </div>
  );
}
