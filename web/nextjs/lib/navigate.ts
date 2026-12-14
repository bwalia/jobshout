/**
 * Client-side navigation from outside React (toast actions, API helpers).
 * `window.location.href = …` reloads the whole app — the menu, the top bar
 * and every cached query — and shows the full-screen loader; this uses the
 * app router instead once the shell has registered it.
 */
type Push = (href: string) => void;

let push: Push | null = null;

/** Called by the app shell with its router; returns the unregister. */
export function setAppNavigator(fn: Push): () => void {
  push = fn;
  return () => {
    if (push === fn) push = null;
  };
}

/** Go to an in-app href without a full page load (falls back to one). */
export function navigate(href: string): void {
  if (push) push(href);
  else window.location.href = href;
}
