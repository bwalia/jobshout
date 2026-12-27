// Rings for a call while JobShout is closed. It does nothing else: no caching,
// and it never sees the page's requests. Messages: server/internal/phone/wake.go.
const TAG = "jobshout-call";

const pages = async () =>
  (await self.clients.matchAll({ type: "window", includeUncontrolled: true })).filter((c) => new URL(c.url).pathname.startsWith("/panel"));

async function told({ kind, name, ai }) {
  // The page rings by itself while someone is looking at it.
  const looking = (await pages()).some((c) => c.visibilityState === "visible");
  if (kind === "over" || looking) {
    (await self.registration.getNotifications({ tag: TAG })).forEach((n) => n.close());
    return;
  }
  const who = name || "Someone";
  const shared = { tag: TAG, icon: "/apple-icon.png" };
  if (kind === "missed") await self.registration.showNotification(`Missed call from ${who}`, { ...shared, body: "Open JobShout to call back." });
  else if (kind === "call")
    await self.registration.showNotification(`${who} is calling`, {
      ...shared,
      body: ai ? "Put through by the AI Receptionist. Open JobShout to answer." : "Open JobShout to answer.",
      renotify: true, requireInteraction: true, vibrate: [500, 300, 500, 1200, 500, 300, 500, 1200, 500, 300, 500],
    });
}

self.addEventListener("push", (e) => e.waitUntil(told(e.data.json())));

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  e.waitUntil(pages().then(([open]) => (open ? open.focus() : self.clients.openWindow("/panel/phone"))));
});
