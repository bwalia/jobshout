// Shared look for the sign-in and sign-up forms (fixed light palette).

export const authLabelClass = "block text-sm font-semibold text-[#16213a]";

/** Text input. Add `pl-10` / `pr-16` when an icon or toggle sits inside. */
export const authInputClass =
  "block w-full rounded-xl border bg-[#fbfaf7] px-3.5 py-[13px] text-[15px] text-[#16213a] placeholder:text-[#767c87] transition-[border-color,box-shadow,background-color] focus:bg-white focus:outline-none focus:ring-4 disabled:opacity-60";

export function authInputState(invalid: boolean): string {
  return invalid
    ? "border-[#d64545] focus:border-[#d64545] focus:ring-[#d64545]/15"
    : "border-[#d9d5cc] focus:border-[#2a3f8a] focus:ring-[#2a3f8a]/[.12]";
}

export const authPrimaryButtonClass =
  "inline-flex w-full items-center justify-center gap-2 rounded-xl bg-gradient-to-b from-[#22345a] to-[#16213a] px-4 py-3.5 text-[15px] font-semibold text-white shadow-[0_8px_20px_rgba(22,33,58,.25)] transition-[filter,box-shadow] hover:brightness-110 focus-visible:outline-none focus-visible:ring-4 focus-visible:ring-[#2a3f8a]/30 focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-70";

export const authLinkClass =
  "rounded-sm font-semibold text-[#2a3f8a] hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#2a3f8a]";

export function AuthSpinner() {
  return (
    <span
      aria-hidden="true"
      className="h-4 w-4 animate-spin rounded-full border-2 border-white/40 border-t-white"
    />
  );
}

export function AuthErrorBox({ id, children }: { id?: string; children: React.ReactNode }) {
  return (
    <div
      id={id}
      role="alert"
      className="flex gap-2.5 rounded-xl border border-[#f1c4c4] bg-[#fdf2f2] px-3.5 py-3 text-sm leading-5 text-[#9b1c1c]"
    >
      <span aria-hidden="true">⚠️</span>
      <span>{children}</span>
    </div>
  );
}
