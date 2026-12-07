"use client";

import { useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import axios from "axios";
import Link from "next/link";
import { CreditCard, KeyRound, Loader2, X } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  checkModelAccess,
  MODEL_ACCESS_PAGE,
  saveProviderKey,
  setAccessMode,
  startCheckout,
  testProviderKey,
} from "@/lib/api/model-access";
import { modelAccessKeys, useModelAccess } from "@/lib/hooks/useModelAccess";
import { planName } from "@/components/llm/ModelAccessSection";
import { GetKeyLink } from "@/components/ai/GetKeyLink";
import { accountOf, hasOwnKeyOption, isSelfHosted, keyInfo } from "@/lib/config/provider-keys";
import { ACCESS_DIALOG } from "@/lib/strings/ai";
import type { AccessDecision, ModelKind } from "@/lib/types/model-access";

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  kind?: ModelKind;
  provider: string;
  model: string;
  decision?: AccessDecision;
  /** Called once the org can use the model; the caller sends the kept message. */
  onUnlocked: () => void;
  /** Called before leaving for Stripe, so the typed message survives the trip. */
  onLeave?: () => void;
  /** Where focus goes when the pop-up closes (the message box). */
  returnFocus?: () => void;
}

/**
 * Shown when someone picks a model they can't use yet. Two ways in — a
 * JobShout subscription or their own API key — and "Not now". The typed
 * message is kept by the caller and sent once access works. A centred dialog
 * on larger screens, a bottom sheet on phones.
 */
export function AccessDialog({
  open,
  onOpenChange,
  kind = "text",
  provider,
  model,
  decision,
  onUnlocked,
  onLeave,
  returnFocus,
}: Props) {
  const qc = useQueryClient();
  const { data: state } = useModelAccess();
  const account = accountOf(provider);
  const info = keyInfo(provider);
  // JobShout's own models run on JobShout's servers: there is no key to add.
  const selfHosted = isSelfHosted(provider);
  // Self-hosted models and Claude on Bedrock: subscription only.
  const noKey = !hasOwnKeyOption(provider);
  const access = state?.providers.find((p) => p.provider === account);
  const plan = planName(state?.plans ?? [], decision?.required_plan || "pro");
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState<"key" | "test" | "sub" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const recheck = async (): Promise<boolean> => {
    await qc.invalidateQueries({ queryKey: modelAccessKeys.all });
    const [r] = await checkModelAccess([{ kind, provider, model }]);
    return !!r?.decision.allowed;
  };

  const fail = (e: unknown, fallback: string) => {
    if (axios.isAxiosError(e) && e.response?.status === 403 && !(e.response.data as { code?: string })?.code) {
      setError(ACCESS_DIALOG.notAdmin);
    } else {
      setError(fallback);
    }
  };

  const submitOwnKey = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    setStatus(null);
    setBusy("key");
    try {
      if (access?.access_mode !== "own_key") await setAccessMode(account, "own_key");
      if (key.trim()) await saveProviderKey(account, key.trim());
      setKey("");
      setBusy("test");
      const t = await testProviderKey(account, model);
      if (!t.ok) {
        await qc.invalidateQueries({ queryKey: modelAccessKeys.all });
        setError(ACCESS_DIALOG.keyRejected);
        return;
      }
      if (await recheck()) {
        setStatus(ACCESS_DIALOG.keyWorks);
        toast.success(ACCESS_DIALOG.successKey(info.account));
        onUnlocked();
      } else {
        setError(ACCESS_DIALOG.keyRejected);
      }
    } catch (err) {
      fail(err, ACCESS_DIALOG.keyRejected);
    } finally {
      setBusy(null);
    }
  };

  const chooseSubscription = async () => {
    setError(null);
    setBusy("sub");
    try {
      // Already subscribed but this provider is set to the org's own key: switch it back.
      if (state?.subscription?.active && access?.access_mode === "own_key") {
        await setAccessMode(account, "platform_subscription");
        if (await recheck()) {
          toast.success(ACCESS_DIALOG.successSubscription);
          onUnlocked();
          return;
        }
      }
      onLeave?.();
      window.location.href = await startCheckout(decision?.required_plan || "pro");
    } catch (err) {
      fail(err, ACCESS_DIALOG.notAdmin);
    } finally {
      setBusy(null);
    }
  };

  const canCheckout = !!state?.billing.checkout_enabled;
  const subscribed = !!state?.subscription?.active;
  // Subscribed, but the model needs a higher plan.
  const needsUpgrade = subscribed && decision?.reason === "PLAN_UPGRADE_REQUIRED";
  // Subscribed and the plan covers it: the provider is just set to own key.
  const canSwitch = subscribed && access?.access_mode === "own_key" && !needsUpgrade;

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 data-[state=open]:animate-in data-[state=open]:fade-in-0" />
        <Dialog.Content
          data-testid="access-dialog"
          onCloseAutoFocus={(e) => {
            if (returnFocus) {
              e.preventDefault();
              returnFocus();
            }
          }}
          className="fixed inset-x-0 bottom-0 z-50 max-h-[90vh] overflow-y-auto rounded-t-2xl border border-border bg-card p-5 shadow-xl focus:outline-none sm:inset-x-auto sm:bottom-auto sm:left-1/2 sm:top-1/2 sm:w-full sm:max-w-lg sm:-translate-x-1/2 sm:-translate-y-1/2 sm:rounded-xl sm:p-6"
        >
          <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-border sm:hidden" aria-hidden />
          <div className="flex items-start justify-between gap-3">
            <div>
              <Dialog.Title className="text-base font-semibold">{ACCESS_DIALOG.title}</Dialog.Title>
              <Dialog.Description className="mt-1 text-sm text-muted-foreground">
                {ACCESS_DIALOG.description(model)} {ACCESS_DIALOG.kept}
              </Dialog.Description>
            </div>
            <Dialog.Close
              aria-label={ACCESS_DIALOG.close}
              className="rounded-md p-1 text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <X className="h-4 w-4" aria-hidden />
            </Dialog.Close>
          </div>

          <div className="mt-4 space-y-3">
            {/* JobShout subscription */}
            <section className="rounded-lg border border-border p-4" aria-labelledby="access-sub-title">
              <h3 id="access-sub-title" className="flex items-center gap-2 text-sm font-semibold">
                <CreditCard className="h-4 w-4 text-primary" aria-hidden />{" "}
                {subscribed ? ACCESS_DIALOG.subscriptionTitleSubscribed : ACCESS_DIALOG.subscriptionTitle}
              </h3>
              <p className="mt-1 text-sm text-muted-foreground">
                {needsUpgrade
                  ? ACCESS_DIALOG.upgradeBody(plan, model)
                  : selfHosted
                    ? ACCESS_DIALOG.selfHostedBody(plan)
                    : ACCESS_DIALOG.subscriptionBody}
              </p>
              {selfHosted && !subscribed && decision?.limit ? (
                <p className="mt-1 text-sm text-muted-foreground">{ACCESS_DIALOG.freeUsedUp(decision.limit)}</p>
              ) : null}
              <div className="mt-3">
                {canSwitch || (canCheckout && !needsUpgrade) ? (
                  <button
                    type="button"
                    onClick={chooseSubscription}
                    disabled={busy !== null}
                    className="inline-flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
                  >
                    {busy === "sub" && <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden />}
                    {canSwitch ? ACCESS_DIALOG.switchToSubscription : ACCESS_DIALOG.subscriptionCta}
                  </button>
                ) : (
                  <Link
                    href={`${MODEL_ACCESS_PAGE}#subscription`}
                    onClick={onLeave}
                    className="inline-flex rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90"
                  >
                    {needsUpgrade ? ACCESS_DIALOG.upgradeCta : ACCESS_DIALOG.subscriptionCta}
                  </Link>
                )}
              </div>
            </section>

            {noKey ? (
              <p className="px-1 text-sm text-muted-foreground">
                {selfHosted ? ACCESS_DIALOG.selfHostedNoKey : ACCESS_DIALOG.bedrockNoKey}
              </p>
            ) : (
              /* Own key */
            <section className="rounded-lg border border-border p-4" aria-labelledby="access-key-title">
              <div className="flex items-center justify-between gap-2">
                <h3 id="access-key-title" className="flex items-center gap-2 text-sm font-semibold">
                  <KeyRound className="h-4 w-4 text-primary" aria-hidden /> {ACCESS_DIALOG.ownKeyTitle}
                </h3>
                <GetKeyLink provider={provider} />
              </div>
              <p className="mt-1 text-sm text-muted-foreground">{ACCESS_DIALOG.ownKeyBody(info.account)}</p>
              {access?.has_key && (
                <p className="mt-2 text-xs text-muted-foreground">
                  {ACCESS_DIALOG.keySaved(access.key_last4 ?? "")}
                </p>
              )}
              <form className="mt-3 space-y-2" onSubmit={submitOwnKey}>
                <label htmlFor="access-key-input" className="sr-only">
                  {ACCESS_DIALOG.keyLabel(info.account)}
                </label>
                <div className="flex gap-2">
                  <input
                    id="access-key-input"
                    type="password"
                    autoComplete="off"
                    spellCheck={false}
                    value={key}
                    onChange={(e) => setKey(e.target.value)}
                    placeholder={info.prefix ? `${info.prefix}…` : ACCESS_DIALOG.keyLabel(info.account)}
                    aria-describedby="access-key-hint"
                    className="h-9 min-w-0 flex-1 rounded-md border border-input bg-background px-2.5 text-sm"
                  />
                  <button
                    type="submit"
                    disabled={busy !== null || (!key.trim() && !access?.has_key)}
                    className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-border px-3 text-sm font-medium hover:bg-secondary disabled:opacity-50"
                  >
                    {(busy === "key" || busy === "test") && <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden />}
                    {busy === "test"
                      ? ACCESS_DIALOG.testing
                      : key.trim() || !access?.has_key
                        ? ACCESS_DIALOG.saveAndTest
                        : ACCESS_DIALOG.testConnection}
                  </button>
                </div>
                <p id="access-key-hint" className="text-xs text-muted-foreground">
                  {info.prefix ? ACCESS_DIALOG.keyHint(info.prefix) + " " : ""}
                  {ACCESS_DIALOG.keyStored}
                </p>
              </form>
            </section>
            )}
          </div>

          <div aria-live="polite" className="mt-3 min-h-[1.25rem] text-sm">
            {error && (
              <p role="alert" className="text-red-700 dark:text-red-400">
                {error}
              </p>
            )}
            {status && <p className="text-green-700 dark:text-green-400">{status}</p>}
          </div>

          <div className="mt-2 flex justify-end">
            <Dialog.Close className="rounded-md px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-secondary hover:text-foreground">
              {ACCESS_DIALOG.notNow}
            </Dialog.Close>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
