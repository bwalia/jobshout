"use client";

import Link from "next/link";
import { AlertTriangle, ArrowRight, Loader2 } from "lucide-react";
import { useAlternatives } from "@/lib/hooks/useModelAccess";
import { MODEL_ACCESS_PAGE } from "@/lib/api/model-access";
import { providerName } from "@/components/agent/ModelPicker";
import { formatResetDate, MODEL_ERROR, MODEL_ERROR_TITLE } from "@/lib/strings/ai";
import type { ModelAlternative, ModelError, ModelKind } from "@/lib/types/model-access";

/**
 * Why a chosen model failed, in plain words, with what to do next: up to
 * three models usable now (one click switches and resends; nothing switches
 * by itself), or, when there are none, upgrade or add a key.
 */
export function ModelErrorNotice({
  error,
  kind = "text",
  onSwitch,
  onRetry,
  disabled,
}: {
  error: ModelError;
  kind?: ModelKind;
  onSwitch: (alt: ModelAlternative) => void;
  onRetry?: () => void;
  disabled?: boolean;
}) {
  const alts = useAlternatives(
    error.suggest_alternatives
      ? { kind, provider: error.provider, model: error.model, code: error.code }
      : null
  );
  const title = MODEL_ERROR_TITLE[error.code] ?? MODEL_ERROR_TITLE.MODEL_ERROR;
  const details: string[] = [];
  if (error.code === "PROVIDER_QUOTA_EXCEEDED" && error.own_key) details.push(MODEL_ERROR.ownQuota);
  if (error.reset_at) details.push(MODEL_ERROR.resetsOn(formatResetDate(error.reset_at)));
  if (error.code === "RATE_LIMITED" && error.retry_after_seconds) details.push(MODEL_ERROR.retryIn(error.retry_after_seconds));
  const list = (alts.data ?? []).slice(0, 3);
  const none = error.suggest_alternatives && alts.isSuccess && list.length === 0;

  return (
    <div
      role="alert"
      aria-live="assertive"
      data-testid="model-error"
      data-code={error.code}
      className="mb-2 rounded-xl border border-amber-300 bg-amber-50 px-3.5 py-3 text-amber-950 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-50"
    >
      <div className="flex items-start gap-2.5">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-700 dark:text-amber-300" aria-hidden />
        <div className="min-w-0 flex-1">
          <p className="text-sm font-semibold">{title}</p>
          <p className="mt-0.5 text-sm leading-6">{error.message || MODEL_ERROR.fallback}</p>
          {details.length > 0 && <p className="text-sm leading-6">{details.join(" ")}</p>}

          {alts.isLoading && (
            <p className="mt-2 flex items-center gap-1.5 text-xs">
              <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden /> {MODEL_ERROR.alternativesLabel}…
            </p>
          )}
          {list.length > 0 && (
            <div className="mt-2.5">
              <p className="text-xs font-medium">{MODEL_ERROR.alternativesLabel}</p>
              <div className="mt-1.5 flex flex-wrap gap-2">
                {list.map((a) => (
                  <button
                    key={`${a.provider}/${a.model}`}
                    type="button"
                    disabled={disabled}
                    onClick={() => onSwitch(a)}
                    data-testid="continue-with"
                    className="inline-flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    {MODEL_ERROR.continueWith(`${providerName(a.provider)} · ${a.model}`)}
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden />
                  </button>
                ))}
              </div>
            </div>
          )}
          {(none || !error.suggest_alternatives) && (
            <div className="mt-2.5">
              {none && <p className="text-xs">{MODEL_ERROR.noAlternatives}</p>}
              <div className="mt-1.5 flex flex-wrap gap-2">
                <Link
                  href={`${MODEL_ACCESS_PAGE}#subscription`}
                  className="rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:opacity-90"
                >
                  {MODEL_ERROR.upgrade}
                </Link>
                <Link
                  href={MODEL_ACCESS_PAGE}
                  className="rounded-md border border-amber-400 px-3 py-1.5 text-xs font-medium hover:bg-amber-100 dark:hover:bg-amber-900/40"
                >
                  {MODEL_ERROR.addKey}
                </Link>
              </div>
            </div>
          )}
          {onRetry && error.code === "RATE_LIMITED" && (
            <button
              type="button"
              onClick={onRetry}
              disabled={disabled}
              className="mt-2 text-xs font-medium underline underline-offset-2 disabled:opacity-50"
            >
              {MODEL_ERROR.retry}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
