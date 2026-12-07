/** Access to the built-in models: a JobShout subscription or the org's own key, per provider. */

export type AccessMode = "platform_subscription" | "own_key";
export type KeyStatus = "unchecked" | "valid" | "invalid";
export type ModelKind = "text" | "image";
export type AccessReason =
  | "SUBSCRIPTION_REQUIRED"
  | "PLAN_UPGRADE_REQUIRED"
  | "OWN_KEY_MISSING"
  | "OWN_KEY_INVALID"
  | "PLAN_LIMIT_REACHED";

export interface Plan {
  code: string;
  name: string;
  rank: number;
  description: string;
}

export interface AccessRule {
  id: string;
  kind: ModelKind;
  provider: string;
  model: string;
  access_type: "free" | "subscription";
  required_plan?: string;
}

export interface ProviderAccess {
  provider: string;
  access_mode: AccessMode;
  has_key: boolean;
  key_last4?: string;
  key_status?: KeyStatus;
  last_checked_at?: string;
  last_error?: string;
}

export interface OrgSubscription {
  plan_code: string;
  status: "none" | "active" | "trialing" | "past_due" | "canceled";
  current_period_end?: string;
  source: "stripe" | "admin";
  active: boolean;
}

export interface ModelAccessState {
  enforcement: "off" | "log" | "on";
  is_platform_admin: boolean;
  internal_org: boolean;
  subscription: OrgSubscription | null;
  plans: Plan[];
  providers: ProviderAccess[];
  rules: AccessRule[];
  billing: { checkout_enabled: boolean; portal_enabled: boolean };
}

export interface CheckItem {
  kind: ModelKind;
  provider: string;
  model: string;
}

export interface AccessDecision {
  allowed: boolean;
  key_source?: "platform" | "customer";
  reason?: AccessReason;
  message?: string;
  access_type: "free" | "subscription";
  required_plan?: string;
  /** Included because the org is internal (no subscription needed). */
  bypassed?: boolean;
  access_mode?: AccessMode;
  internal?: boolean;
  limit?: number;
  used?: number;
  reset_at?: string;
  /** Running on the monthly free allowance (no subscription, self-hosted models). */
  free_allowance?: boolean;
}

export interface CheckResult extends CheckItem {
  account?: string;
  decision: AccessDecision;
}

/** A failed model call as the customer sees it (server: internal/modelerr). */
export interface ModelError {
  code: string;
  message: string;
  provider?: string;
  model?: string;
  /** The call ran on the org's own key: a quota is their provider account's. */
  own_key?: boolean;
  retry_after_seconds?: number;
  reset_at?: string;
  limit?: number;
  used?: number;
  suggest_alternatives: boolean;
}

/** A model the org can use right now, offered after another one failed. */
export interface ModelAlternative {
  provider: string;
  model: string;
  kind: ModelKind;
  key_source: "platform" | "customer";
  tier?: string;
}

/** One allowance of the org's plan and this month's use of it. */
export interface UsageMeter {
  kind: ModelKind;
  provider: string;
  model: string;
  limit: number;
  used: number;
  reset_at: string;
}

export interface KeyTestResult {
  ok: boolean;
  key_status: KeyStatus;
  error?: string;
}
