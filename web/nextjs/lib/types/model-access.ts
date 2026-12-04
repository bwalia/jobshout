/** Access to the built-in models: a JobShout subscription or the org's own key, per provider. */

export type AccessMode = "platform_subscription" | "own_key";
export type KeyStatus = "unchecked" | "valid" | "invalid";
export type ModelKind = "text" | "image";
export type AccessReason =
  | "SUBSCRIPTION_REQUIRED"
  | "PLAN_UPGRADE_REQUIRED"
  | "OWN_KEY_MISSING"
  | "OWN_KEY_INVALID";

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
}

export interface CheckResult extends CheckItem {
  account?: string;
  decision: AccessDecision;
}

export interface KeyTestResult {
  ok: boolean;
  key_status: KeyStatus;
  error?: string;
}
