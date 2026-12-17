import axios from "axios";
import {
  API_BASE_URL,
  apiClient,
  apiErrorMessage,
  isRequestTimeout,
} from "@/lib/api/client";

export interface AuthUser {
  id: string;
  email: string;
  full_name: string;
  avatar_url: string | null;
  role: string;
  org_id: string | null;
  created_at: string;
  updated_at: string;
}

export interface AuthResponse {
  access_token: string;
  refresh_token: string;
  user: AuthUser;
}

export interface LoginPayload {
  email: string;
  password: string;
}

export interface RegisterPayload {
  email: string;
  password: string;
  full_name: string;
  org_name: string;
}

const ACCESS_TOKEN_KEY = "access_token";
const REFRESH_TOKEN_KEY = "refresh_token";

export function getAccessToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(ACCESS_TOKEN_KEY);
}

export function getRefreshToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(REFRESH_TOKEN_KEY);
}

export function setTokens(accessToken: string, refreshToken: string): void {
  localStorage.setItem(ACCESS_TOKEN_KEY, accessToken);
  localStorage.setItem(REFRESH_TOKEN_KEY, refreshToken);
}

export function clearTokens(): void {
  localStorage.removeItem(ACCESS_TOKEN_KEY);
  localStorage.removeItem(REFRESH_TOKEN_KEY);
}

export async function loginUser(payload: LoginPayload): Promise<AuthResponse> {
  const { data } = await apiClient.post<AuthResponse>(
    "/auth/login",
    payload
  );
  setTokens(data.access_token, data.refresh_token);
  return data;
}

export async function registerUser(
  payload: RegisterPayload
): Promise<AuthResponse> {
  const { data } = await apiClient.post<AuthResponse>(
    "/auth/register",
    payload
  );
  setTokens(data.access_token, data.refresh_token);
  return data;
}

export async function refreshAccessToken(): Promise<string | null> {
  const refreshToken = getRefreshToken();
  if (!refreshToken) return null;

  try {
    const { data } = await apiClient.post<AuthResponse>("/auth/refresh", {
      refresh_token: refreshToken,
    });
    setTokens(data.access_token, data.refresh_token);
    return data.access_token;
  } catch {
    clearTokens();
    return null;
  }
}

export async function fetchCurrentUser(): Promise<AuthUser | null> {
  try {
    const { data } = await apiClient.get<AuthUser>("/auth/me");
    return data;
  } catch {
    return null;
  }
}

/** Redirect sign-in providers the web offers ("Continue with …"). */
export type SignInProvider = "google" | "apple" | "facebook" | "linkedin";

export const SIGN_IN_PROVIDERS: readonly SignInProvider[] = ["google", "apple", "facebook", "linkedin"];

const PROVIDER_LABELS: Record<SignInProvider, string> = {
  google: "Google",
  apple: "Apple",
  facebook: "Facebook",
  linkedin: "LinkedIn",
};

export function signInProviderLabel(provider: string | null | undefined): string {
  return PROVIDER_LABELS[provider as SignInProvider] ?? "Google";
}

/**
 * The message for a ?error= code the API put on /login or /signup after a
 * redirect sign-in. Older redirects carry no ?provider=; those were Google.
 */
export function signInErrorMessage(
  code: string | null,
  provider?: string | null
): string | null {
  if (!code) return null;
  const label = signInProviderLabel(provider);
  switch (code) {
    case "denied":
      return `${label} sign-in was cancelled.`;
    case "not_configured":
      return `${label} sign-in is not configured on this server.`;
    case "invalid_state":
      return `${label} sign-in expired. Try again.`;
    case "unverified_email":
      if (provider === "linkedin") {
        return "LinkedIn didn't share a verified email address. Confirm your primary email on LinkedIn, or sign up with email.";
      }
      if (provider === "facebook") {
        return "Facebook didn't share an email address. Add and confirm an email on Facebook (or allow JobShout to see it), or sign up with email.";
      }
      return `That ${label} account's email is not verified.`;
    case "missing_code":
      return `${label} sign-in did not complete. Try again.`;
    default:
      return `${label} sign-in failed. Try again.`;
  }
}

export class SignInCompleteError extends Error {
  constructor(
    readonly code: "expired" | "failed",
    provider: SignInProvider = "google"
  ) {
    const label = signInProviderLabel(provider);
    super(code === "expired" ? `${label} sign-in expired. Try again.` : `${label} sign-in failed. Try again.`);
    this.name = "SignInCompleteError";
  }
}

/** API v1 root for redirect sign-in browser calls (status, start, complete). */
export function authApiV1Base(): string {
  const env = API_BASE_URL.replace(/\/$/, "");
  if (typeof window !== "undefined") {
    try {
      if (env) {
        const api = new URL(env);
        if (api.origin !== window.location.origin) {
          return `${env}/api/v1`;
        }
      }
    } catch {
      // Empty NEXT_PUBLIC_API_URL in cluster image builds.
    }
    return `${window.location.origin}/api/v1`;
  }
  return env ? `${env}/api/v1` : "/api/v1";
}

export function signInStartHref(
  provider: SignInProvider,
  opts?: { intent?: "login" | "signup"; orgName?: string }
): string {
  const params = new URLSearchParams();
  params.set("intent", opts?.intent ?? "login");
  const orgName = opts?.orgName?.trim();
  if (orgName) params.set("org_name", orgName);
  return `${authApiV1Base()}/auth/${provider}/start?${params.toString()}`;
}

/** Which "Continue with …" buttons this server can complete. */
export async function fetchSignInProviders(): Promise<Record<SignInProvider, boolean>> {
  const off: Record<SignInProvider, boolean> = {
    google: false,
    apple: false,
    facebook: false,
    linkedin: false,
  };
  try {
    // Plain axios: a stale Bearer on apiClient must not 401-refresh this public probe.
    const { data } = await axios.get<Partial<Record<SignInProvider, boolean>>>(
      `${authApiV1Base()}/auth/providers`
    );
    return {
      google: Boolean(data.google),
      apple: Boolean(data.apple),
      facebook: Boolean(data.facebook),
      linkedin: Boolean(data.linkedin),
    };
  } catch {
    // An API from before /auth/providers still answers the Google probe.
    return { ...off, google: await fetchGoogleAuthEnabled() };
  }
}

export async function fetchGoogleAuthEnabled(): Promise<boolean> {
  try {
    const { data } = await axios.get<{ enabled: boolean }>(
      `${authApiV1Base()}/auth/google/status`
    );
    return Boolean(data.enabled);
  } catch {
    return false;
  }
}

/**
 * Providers whose one-time ticket arrives in an HttpOnly cookie on the
 * callback's origin instead of ?ticket= (the API binds the sign-in to this
 * browser). Google still uses the URL ticket.
 */
export const COOKIE_TICKET_PROVIDERS: readonly SignInProvider[] = ["apple", "facebook", "linkedin"];

const inFlightSignIns = new Map<string, Promise<AuthResponse>>();

/**
 * Swap the one-time ticket from a redirect sign-in for JobShout tokens. With
 * no ticket, the browser's HttpOnly ticket cookie carries it. Concurrent calls
 * for the same ticket share one request: the ticket works once, and React may
 * run the callback effect twice.
 */
export function completeSignIn(
  provider: SignInProvider,
  ticket: string | null
): Promise<AuthResponse> {
  const key = `${provider}:${ticket ?? "cookie"}`;
  const pending = inFlightSignIns.get(key);
  if (pending) return pending;
  const p = exchangeSignInTicket(provider, ticket).finally(() => {
    inFlightSignIns.delete(key);
  });
  inFlightSignIns.set(key, p);
  return p;
}

async function exchangeSignInTicket(
  provider: SignInProvider,
  ticket: string | null
): Promise<AuthResponse> {
  // The ticket cookie lives on the callback page's own origin, so cookie
  // providers post there; URL tickets go to the configured API base.
  const base = ticket ? authApiV1Base() : `${window.location.origin}/api/v1`;
  try {
    // Do not use apiClient: its 401 interceptor redirects to /login and
    // swallows an expired ticket before the callback page can explain it.
    const { data } = await axios.post<AuthResponse>(
      `${base}/auth/${provider}/complete`,
      ticket ? { ticket } : {}
    );
    setTokens(data.access_token, data.refresh_token);
    return data;
  } catch (err) {
    if (axios.isAxiosError(err) && err.response?.status === 401) {
      throw new SignInCompleteError("expired", provider);
    }
    throw new SignInCompleteError("failed", provider);
  }
}

/**
 * The message a sign-in or sign-up form shows when the request fails. The
 * server's own message says what went wrong and what to do; when there is no
 * response at all, say why and what to try instead of axios's "Network Error".
 */
export function authErrorMessage(err: unknown, fallback: string): string {
  if (isRequestTimeout(err)) {
    return "JobShout took too long to respond. Please check your connection and try again in a moment.";
  }
  if (axios.isAxiosError(err) && !err.response) {
    return "We couldn't reach JobShout. Check your internet connection, turn off any VPN or ad blocker that might block the site, and try again.";
  }
  if (axios.isAxiosError(err) && err.response?.status === 429) {
    return "Too many attempts in a short time. Please wait a minute and try again.";
  }
  return apiErrorMessage(err, fallback);
}
