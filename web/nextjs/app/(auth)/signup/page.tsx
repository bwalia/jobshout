"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import {
  authErrorMessage,
  signInErrorMessage,
  registerUser,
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

const inputClass = `${authInputClass} ${authInputState(false)}`;

export default function SignupPage() {
  const router = useRouter();
  const setUser = useAuthStore((s) => s.setUser);
  const [fullName, setFullName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [orgName, setOrgName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const fromProvider = signInErrorMessage(params.get("error"), params.get("provider"));
    if (fromProvider) setError(fromProvider);
    // The landing page's "Shout a job" box sends ?brief=…. Keep it as the chat
    // draft (sessionStorage, so it also survives the OAuth round trip):
    // Chat puts it back in the composer after sign-up instead of losing it.
    const brief = params.get("brief")?.trim();
    if (brief) chatDraft.set(brief.slice(0, 280));
  }, []);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setLoading(true);

    try {
      const data = await registerUser({
        email,
        password,
        full_name: fullName,
        org_name: orgName,
      });
      setUser(data.user);
      router.push("/chat");
    } catch (err: unknown) {
      const message =
        authErrorMessage(err, "We couldn't create your account. Please check your details and try again.");
      setError(message);
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="font-display text-[30px] font-bold leading-tight tracking-[-.8px] text-[#16213a]">
          Create your account
        </h1>
        <p className="mt-1.5 text-[15px] text-[#5b6475]">
          Start managing your AI teams with JobShout
        </p>
      </div>

      <form onSubmit={handleSubmit} className="space-y-4">
        {error && <AuthErrorBox>{error}</AuthErrorBox>}

        <div className="space-y-1.5">
          <label htmlFor="fullName" className={authLabelClass}>
            Full Name
          </label>
          <input
            id="fullName"
            type="text"
            required
            autoComplete="name"
            value={fullName}
            onChange={(e) => setFullName(e.target.value)}
            className={inputClass}
            placeholder="John Doe"
          />
        </div>

        <div className="space-y-1.5">
          <label htmlFor="email" className={authLabelClass}>
            Email
          </label>
          <input
            id="email"
            type="email"
            required
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className={inputClass}
            placeholder="you@company.com"
          />
        </div>

        <div className="space-y-1.5">
          <label htmlFor="orgName" className={authLabelClass}>
            Organization Name
          </label>
          <input
            id="orgName"
            type="text"
            required
            value={orgName}
            onChange={(e) => setOrgName(e.target.value)}
            className={inputClass}
            placeholder="Acme Inc."
          />
        </div>

        <div className="space-y-1.5">
          <label htmlFor="password" className={authLabelClass}>
            Password
          </label>
          <input
            id="password"
            type="password"
            required
            minLength={8}
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className={inputClass}
            placeholder="Minimum 8 characters"
          />
        </div>

        <button
          type="submit"
          disabled={loading}
          aria-busy={loading}
          className={authPrimaryButtonClass}
        >
          {loading ? (
            <>
              <AuthSpinner />
              Creating account…
            </>
          ) : (
            "Create account"
          )}
        </button>
      </form>

      <SocialSignInButtons intent="signup" orgName={orgName} />

      <p className="text-center text-sm text-[#5b6475]">
        Already have an account?{" "}
        <Link
          href="/login"
          className={authLinkClass}
        >
          Sign in
        </Link>
      </p>
    </div>
  );
}
