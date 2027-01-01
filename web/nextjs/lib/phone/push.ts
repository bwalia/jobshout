import axios from "axios";
import { addPushBrowser, getPushKey, removePushBrowser } from "@/lib/api/phone";

/** no: nothing to offer. hidden: shown while JobShout is behind another tab.
 *  closed: also rings while it is closed. can-*: may be turned on. */
export type Ringing = "no" | "blocked" | "hidden" | "closed" | "can-hidden" | "can-closed";

const supported = () => "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;

/** This browser's subscription, if it has one. */
async function current() {
  if (!supported()) return null;
  const worker = await navigator.serviceWorker.getRegistration("/sw.js");
  return (await worker?.pushManager.getSubscription()) ?? null;
}

/** The server's key, or nothing if it does not ring closed browsers. */
async function serverKey(): Promise<string | undefined> {
  try {
    return await getPushKey();
  } catch (e) {
    if (axios.isAxiosError(e) && e.response?.status === 404) return undefined;
    throw e;
  }
}

export async function ringingHere(): Promise<Ringing> {
  if (typeof Notification === "undefined") return "no";
  if (Notification.permission === "denied") return "blocked";
  const key = supported() ? await serverKey().catch(() => undefined) : undefined;
  if (key && Notification.permission === "granted" && (await current())) return "closed";
  if (key) return "can-closed";
  return Notification.permission === "granted" ? "hidden" : "can-hidden";
}

export async function ringHere(): Promise<Ringing> {
  if ((await Notification.requestPermission()) !== "granted") return ringingHere();
  const key = supported() ? await serverKey() : undefined;
  if (!key) return "hidden";
  await navigator.serviceWorker.register("/sw.js");
  const { pushManager } = await navigator.serviceWorker.ready;
  const options = { userVisibleOnly: true, applicationServerKey: key };
  const made = await pushManager.subscribe(options).catch(async (e: unknown) => {
    // One made with a key the server no longer has must go first.
    const old = await pushManager.getSubscription();
    if (!old) throw e;
    await old.unsubscribe();
    return pushManager.subscribe(options);
  });
  await addPushBrowser(made.toJSON());
  return "closed";
}

export async function stopRingingHere(): Promise<Ringing> {
  // Never in the way of signing out.
  const mine = await current().catch(() => null);
  if (mine) {
    await Promise.allSettled([removePushBrowser(mine.endpoint), mine.unsubscribe()]);
  }
  return ringingHere();
}

/** Tells the server again who this browser rings for: whoever is signed in. */
export async function keepRingingHere() {
  try {
    const mine = await current();
    if (mine && (await serverKey())) await addPushBrowser(mine.toJSON());
  } catch {
    // Next time JobShout opens.
  }
}
