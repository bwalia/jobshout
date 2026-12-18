"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import axios from "axios";
import {
  authErrorMessage,
  signInErrorMessage,
  loginUser,
} from "@/lib/auth/auth";
import { useAuthStore } from "@/lib/store/auth-store";
import { SocialSignInButtons } from "@/components/auth/SocialSignInButtons";
import { chatDraft } from "@/lib/ask-ai";
import {
  AuthErrorBox,
  AuthSpinner,
  authInputClass,
  authInputState,
  authLabelClass,
  authLinkClass,
  authPrimaryButtonClass,
} from "@/components/auth/auth-ui";

type BadField = "email" | "password" | "both" | null;

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

// Which field a failed sign-in points at. A 401 can't say whether the email
// or the password was wrong, so both are marked.
function badFieldFor(err: unknown): BadField {
  if (!axios.isAxiosError(err) || !err.response) return null;
  if (err.response.status === 401) return "both";
  if (err.response.status === 400) {
    const msg = JSON.stringify(err.response.data ?? "").toLowerCase();
    if (msg.includes("email")) return "email";
    if (msg.includes("password")) return "password";
  }
  return null;
}

export default function LoginPage() {
  const router = useRouter();
  const setUser = useAuthStore((s) => s.setUser);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  // TODO: the API has no remember-me / session-length option yet; tokens
  // always persist. Send this with the login request once one exists.
  const [keepSignedIn, setKeepSignedIn] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [badField, setBadField] = useState<BadField>(null);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const fromProvider = signInErrorMessage(params.get("error"), params.get("provider"));
    if (fromProvider) setError(fromProvider);
    // A brief typed on the landing page before "Sign in": Chat restores it
    // into the composer after login (sessionStorage survives the OAuth round trip).
    const brief = params.get("brief")?.trim();
    if (brief) chatDraft.set(brief.slice(0, 280));
  }, []);

  function fail(message: string, field: BadField) {
    setError(message);
    setBadField(field);
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setBadField(null);

    const trimmed = email.trim();
    if (!trimmed) return fail("Enter the email address you signed up with.", "email");
    if (!EMAIL_RE.test(trimmed)) return fail("That email address doesn't look right. Check it and try again.", "email");
    if (!password) return fail("Enter your password.", "password");

    setLoading(true);
    try {
      const data = await loginUser({ email: trimmed, password });
      setUser(data.user);
      router.push("/chat");
    } catch (err: unknown) {
      const field = badFieldFor(err);
      fail(
        field === "both"
          ? "That email and password don't match. Check them and try again."
          : authErrorMessage(err, "Login failed. Check your credentials."),
        field
      );
    } finally {
      setLoading(false);
    }
  }

  const emailBad = badField === "email" || badField === "both";
  const passwordBad = badField === "password" || badField === "both";

  return (
    <div className="space-y-6">
      <div>
        <h1 className="font-display text-[30px] font-bold leading-tight tracking-[-.8px] text-[#16213a]">
          Welcome back <span aria-hidden="true">👋</span>
        </h1>
        <p className="mt-1.5 text-[15px] text-[#5b6475]">Sign in to pick up where your team left off.</p>
      </div>

      <SocialSignInButtons intent="login" divider="after" />

      <form onSubmit={handleSubmit} noValidate className="space-y-4">
        <div className="space-y-1.5">
          <label htmlFor="email" className={authLabelClass}>
            Email
          </label>
          <div className="relative">
            <span aria-hidden="true" className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-[15px]">
              ✉️
            </span>
            <input
              id="email"
              name="email"
              type="email"
              inputMode="email"
              autoComplete="email"
              autoCapitalize="none"
              spellCheck={false}
              required
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              aria-invalid={emailBad || undefined}
              aria-describedby={emailBad && error ? "login-error" : undefined}
              className={`${authInputClass} ${authInputState(emailBad)} pl-10`}
              placeholder="you@company.com"
            />
          </div>
        </div>

        <div className="space-y-1.5">
          <div className="flex items-baseline justify-between">
            <label htmlFor="password" className={authLabelClass}>
              Password
            </label>
            {/* TODO: there is no password reset flow yet; /forgot-password is a placeholder route. */}
            <Link href="/forgot-password" className={`text-[13px] ${authLinkClass}`}>
              Forgot password?
            </Link>
          </div>
          <div className="relative">
            <span aria-hidden="true" className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-[15px]">
              🔒
            </span>
            <input
              id="password"
              name="password"
              type={showPassword ? "text" : "password"}
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              aria-invalid={passwordBad || undefined}
              aria-describedby={passwordBad && error ? "login-error" : undefined}
              className={`${authInputClass} ${authInputState(passwordBad)} pl-10 pr-16`}
              placeholder="Enter your password"
            />
            <button
              type="button"
              onClick={() => setShowPassword((v) => !v)}
              aria-pressed={showPassword}
              aria-controls="password"
              aria-label={showPassword ? "Hide password" : "Show password"}
              className="absolute right-2 top-1/2 -translate-y-1/2 rounded-lg px-2.5 py-1.5 text-[13px] font-semibold text-[#2a3f8a] hover:bg-[#eef1f8] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#2a3f8a]"
            >
              {showPassword ? "Hide" : "Show"}
            </button>
          </div>
        </div>

        <label className="flex w-fit cursor-pointer items-center gap-2.5 text-sm text-[#2b3445]">
          <input
            type="checkbox"
            name="remember"
            checked={keepSignedIn}
            onChange={(e) => setKeepSignedIn(e.target.checked)}
            className="h-4 w-4 cursor-pointer rounded border-[#bdb8ad] accent-[#16213a] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#2a3f8a] focus-visible:ring-offset-2"
          />
          Keep me signed in for 30 days
        </label>

        {error && <AuthErrorBox id="login-error">{error}</AuthErrorBox>}

        <button type="submit" disabled={loading} aria-busy={loading} className={authPrimaryButtonClass}>
          {loading ? (
            <>
              <AuthSpinner />
              Signing in…
            </>
          ) : (
            <>
              Sign in <span aria-hidden="true">→</span>
            </>
          )}
        </button>
      </form>

      <p className="text-center text-sm text-[#5b6475]">
        New to JobShout?{" "}
        <Link href="/signup" className={authLinkClass}>
          Create an account
        </Link>
      </p>
    </div>
  );
}
