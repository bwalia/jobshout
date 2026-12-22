"use client";

import { useEffect, useState } from "react";
import {
  fetchSignInProviders,
  SIGN_IN_PROVIDERS,
  signInProviderLabel,
  signInStartHref,
  type SignInProvider,
} from "@/lib/auth/auth";

function GoogleMark() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" className="h-5 w-5">
      <path
        fill="#4285F4"
        d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92c-.26 1.37-1.04 2.53-2.21 3.31v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.09z"
      />
      <path
        fill="#34A853"
        d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z"
      />
      <path
        fill="#FBBC05"
        d="M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.07H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.93l2.85-2.22.81-.62z"
      />
      <path
        fill="#EA4335"
        d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.07l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z"
      />
    </svg>
  );
}

function LinkedInMark() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" className="h-5 w-5">
      <path
        fill="#0A66C2"
        d="M20.447 20.452h-3.554v-5.569c0-1.328-.027-3.037-1.852-3.037-1.853 0-2.136 1.445-2.136 2.939v5.667H9.351V9h3.414v1.561h.046c.477-.9 1.637-1.85 3.37-1.85 3.601 0 4.267 2.37 4.267 5.455v6.286zM5.337 7.433a2.062 2.062 0 1 1 0-4.125 2.062 2.062 0 0 1 0 4.125zM7.119 20.452H3.555V9h3.564v11.452zM22.225 0H1.771C.792 0 0 .774 0 1.729v20.542C0 23.227.792 24 1.771 24h20.451C23.2 24 24 23.227 24 22.271V1.729C24 .774 23.2 0 22.222 0h.003z"
      />
    </svg>
  );
}

function AppleMark() {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" className="h-5 w-5">
      <path
        fill="#000"
        d="M16.37 12.73c-.02-2.3 1.88-3.41 1.97-3.46-1.07-1.57-2.74-1.78-3.33-1.8-1.42-.14-2.77.83-3.49.83-.72 0-1.83-.81-3.01-.79-1.55.02-2.98.9-3.78 2.29-1.61 2.8-.41 6.94 1.16 9.21.77 1.11 1.68 2.36 2.88 2.31 1.16-.05 1.6-.75 2.99-.75 1.4 0 1.79.75 3.01.72 1.24-.02 2.03-1.13 2.79-2.25.88-1.29 1.24-2.54 1.26-2.6-.03-.01-2.42-.93-2.45-3.71zM14.08 5.98c.64-.77 1.07-1.85.95-2.92-.92.04-2.03.61-2.69 1.38-.59.68-1.11 1.78-.97 2.83 1.03.08 2.07-.52 2.71-1.29z"
      />
    </svg>
  );
}

// OpsAPI's own mark (opsapi-dashboard/public/opsapi-logo.svg in bwalia/opsapi).
function OpsAPIMark() {
  return (
    <svg aria-hidden="true" viewBox="0 0 48 48" fill="none" className="h-5 w-5">
      <defs>
        <linearGradient id="opsapi-mark" x1="4" y1="4" x2="44" y2="44" gradientUnits="userSpaceOnUse">
          <stop stopColor="#ff3d74" />
          <stop offset="1" stopColor="#c20035" />
        </linearGradient>
      </defs>
      <rect x="3" y="3" width="42" height="42" rx="12.5" fill="url(#opsapi-mark)" />
      <circle cx="24" cy="24" r="10.5" stroke="#fff" strokeWidth="3" strokeOpacity="0.95" />
      <circle cx="24" cy="24" r="3.4" fill="#fff" />
      <circle cx="31.4" cy="16.6" r="4" fill="#fff" />
      <circle cx="31.4" cy="16.6" r="1.7" fill="url(#opsapi-mark)" />
    </svg>
  );
}

const MARKS: Record<SignInProvider, () => React.JSX.Element> = {
  google: GoogleMark,
  apple: AppleMark,
  linkedin: LinkedInMark,
  opsapi: OpsAPIMark,
};

function OrDivider({ label }: { label: string }) {
  return (
    <div className="relative" aria-hidden="true">
      <div className="absolute inset-0 flex items-center">
        <div className="w-full border-t border-[#e7e3da]" />
      </div>
      <div className="relative flex justify-center">
        <span className="bg-white px-3 text-xs font-medium uppercase tracking-[.06em] text-[#6b7280]">
          {label}
        </span>
      </div>
    </div>
  );
}

/**
 * "Continue with Google / LinkedIn / …", one button per provider the server
 * has configured; nothing at all when none is. The divider goes on the side
 * facing the email form: sign-in puts the buttons first ("or with email"
 * after them), sign-up puts them last so the typed organisation name can
 * travel with them.
 */
export function SocialSignInButtons({
  intent,
  orgName,
  divider = "before",
}: {
  intent: "login" | "signup";
  orgName?: string;
  divider?: "before" | "after";
}) {
  const [enabled, setEnabled] = useState<SignInProvider[]>([]);

  useEffect(() => {
    let cancelled = false;
    void fetchSignInProviders().then((on) => {
      if (!cancelled) setEnabled(SIGN_IN_PROVIDERS.filter((p) => on[p]));
    });
    return () => {
      cancelled = true;
    };
  }, []);

  if (enabled.length === 0) return null;

  return (
    <div className="space-y-5">
      {divider === "before" && <OrDivider label="or" />}
      <div className="space-y-3">
        {enabled.map((provider) => {
          const Mark = MARKS[provider];
          return (
            <a
              key={provider}
              href={signInStartHref(provider, { intent, orgName })}
              className="inline-flex h-12 w-full items-center justify-center gap-2.5 rounded-xl border border-[#d9d5cc] bg-white px-4 text-[15px] font-semibold text-[#16213a] transition-colors hover:bg-[#f7f5f0] focus-visible:outline-none focus-visible:ring-4 focus-visible:ring-[#2a3f8a]/20 focus-visible:border-[#2a3f8a]"
            >
              <Mark />
              Continue with {signInProviderLabel(provider)}
            </a>
          );
        })}
      </div>
      {divider === "after" && <OrDivider label="or with email" />}
    </div>
  );
}
