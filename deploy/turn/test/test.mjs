// Real calls between browsers on networks that cannot reach each other.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const { chromium, expect } = createRequire(join(here, "../../../web/nextjs/package.json"))("@playwright/test");
const env = Object.fromEntries(readFileSync(join(here, ".run/env"), "utf8").trim().split("\n").map((l) => l.split("=")));
const WEB = "http://localhost:23021", API = "http://localhost:28491/api/v1", P = "jobshout-turn-test";
const docker = (...a) => execFileSync("docker", a, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });

const results = [];
/** must: the rest makes no sense without it. */
async function check(name, f, must = false) {
  let ok = true, note;
  try { note = await f(); } catch (e) { ok = false; note = String(e.message).split("\n").slice(0, 4).join(" "); }
  results.push(ok);
  console.log(`${String(Math.round(performance.now() / 1000)).padStart(3)} s  ${ok ? "PASS" : "FAIL"}  ${name}${note ? `  (${note})` : ""}`);
  if (!ok && must) { console.log("stopped here"); process.exit(1); }
}

// ── two people in one workspace ──
const post = async (path, body, token = "") => {
  const r = await fetch(API + path, { method: "POST", headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` }, body: JSON.stringify(body) });
  return { status: r.status, body: await r.json().catch(() => null) };
};
const login = async (name) => (await post("/auth/login", { email: `${name}@turn.example`, password: env.SEED_PASSWORD })).body;
if (!(await login("asha"))?.access_token) {
  for (const n of ["Asha Owner", "Ben Caller"])
    await post("/auth/register", { email: `${n.split(" ")[0].toLowerCase()}@turn.example`, password: env.SEED_PASSWORD, full_name: n, org_name: n + " Test" });
  // There is no invitation by API here, so Ben is moved in the test database.
  docker("exec", `${P}-db`, "psql", "-qU", "postgres", "-d", "phone", "-v", "ON_ERROR_STOP=1", "-c", `
    DELETE FROM user_roles WHERE user_id = (SELECT id FROM users WHERE email = 'ben@turn.example');
    UPDATE users SET org_id = (SELECT org_id FROM users WHERE email = 'asha@turn.example'), role = 'member' WHERE email = 'ben@turn.example';
    INSERT INTO user_roles (user_id, role_id, org_id) SELECT u.id, r.id, r.org_id FROM users u JOIN roles r ON r.org_id = u.org_id AND r.name = 'operator' WHERE u.email = 'ben@turn.example';`);
}

async function person(name, port, tcp = false) {
  const browser = await chromium.connect(`ws://127.0.0.1:${port}/browser`);
  const ctx = await browser.newContext({ permissions: ["microphone"] });
  const l = await login(name);
  await ctx.addInitScript(([a, r, tcp]) => {
    localStorage.setItem("access_token", a); localStorage.setItem("refresh_token", r);
    window.pcs = [];
    const Real = RTCPeerConnection;
    const only = (c) => (tcp && c ? { ...c, iceServers: c.iceServers.map((s) => ({ ...s, urls: s.urls.filter((u) => u.endsWith("tcp")) })) } : c);
    window.RTCPeerConnection = class extends Real {
      constructor(c) { super(only(c)); window.pcs.push(this); }
      setConfiguration(c) { super.setConfiguration(only(c)); }
    };
  }, [l.access_token, l.refresh_token, tcp]);
  const page = await ctx.newPage(); page.setDefaultTimeout(10000);
  // DEBUG=1 prints what each page and the server say to each other.
  if (process.env.DEBUG) {
    const at = () => (performance.now() / 1000).toFixed(1);
    page.on("console", (m) => /phone:/.test(m.text()) && console.log(at(), name, m.text().slice(0, 200)));
    page.on("websocket", (w) => {
      if (!w.url().includes("phone-line")) return;
      const show = (way) => ({ payload }) => { const m = JSON.parse(payload); console.log(at(), name, way, m.type, m.reason ?? "", m.data ? (m.data.ice ? m.data.ice.candidate.slice(0, 90) : `${m.data.sdp?.type ?? "again"} ${m.data.n ?? ""}`) : ""); };
      console.log(at(), name, "line open"); w.on("framesent", show("->")).on("framereceived", show("<-")).on("close", () => console.log(at(), name, "line closed"));
    });
  }
  const dock = page.getByRole("region", { name: "Phone call" });
  const p = { page, dock, token: l.access_token, close: () => browser.close(), cut: () => fetch(`http://127.0.0.1:${port + 1}/cut`, { signal: AbortSignal.timeout(3000) }) };
  p.press = (b) => dock.getByRole("button", { name: b }).click();
  p.phase = (x, timeout = 15000) => expect(dock).toHaveAttribute("data-phase", x, { timeout });
  // The dock goes away a few seconds after a call.
  p.idle = (timeout = 15000) => expect(page.locator("[data-phase]:not([data-phase=none])")).toHaveCount(0, { timeout });
  // Each phase from now on and when, however short: [["reconnecting", ms], ...].
  p.watch = () => page.evaluate(() => {
    window.seen = [];
    const look = () => { const x = document.querySelector("[data-phase]")?.dataset.phase; if (x !== window.seen.at(-1)?.[0]) window.seen.push([x, Date.now()]); };
    look(); new MutationObserver(look).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-phase"] });
  });
  p.route = (x) => expect(dock).toContainText(x, { timeout: 8000 });
  p.hears = () => page.evaluate(async () => {
    const ctx = new AudioContext(); await ctx.resume();
    const an = new AnalyserNode(ctx, { fftSize: 4096, smoothingTimeConstant: 0 });
    ctx.createMediaStreamSource(new MediaStream([window.pcs.at(-1).getReceivers()[0].track])).connect(an);
    const d = new Float32Array(an.frequencyBinCount); let best = [-Infinity, 0];
    for (let i = 0; i < 25; i++) { await new Promise((r) => setTimeout(r, 40)); an.getFloatFrequencyData(d); d.forEach((v, k) => { if (v > best[0]) best = [v, k]; }); }
    const hz = (best[1] * ctx.sampleRate) / 4096; await ctx.close(); return { db: Math.round(best[0]), hz: Math.round(hz) };
  });
  p.pair = () => page.evaluate(async () => {
    const s = await window.pcs.at(-1).getStats(); let t; s.forEach((r) => { if (r.type === "transport") t = r; });
    const c = s.get(t.selectedCandidatePairId), l = s.get(c.localCandidateId), r = s.get(c.remoteCandidateId);
    return `${l.candidateType}${l.relayProtocol ? "/" + l.relayProtocol : ""} to ${r.candidateType}, ${Math.round(c.currentRoundTripTime * 1000)} ms there and back`;
  });
  await page.goto(`${WEB}/panel/phone`);
  await expect(page.getByText("Ready for calls")).toBeVisible({ timeout: 60000 });
  return p;
}
const near = async (p, hz) => { let h; for (let i = 0; i < 6; i++) { h = await p.hears(); if (Math.abs(h.hz - hz) < 40 && h.db > -60) return `${h.hz} Hz at ${h.db} dB`; } throw new Error(`heard ${JSON.stringify(h)}, wanted ${hz} Hz`); };
const both = (ben, asha) => async () => (await Promise.all([near(asha, 1300), near(ben, 500)])).join(", ");
const talk = async (from, to) => {
  await from.page.getByRole("button", { name: "Call Asha Owner" }).click();
  await to.phase("incoming"); const t = Date.now(); await to.press("Accept");
  await Promise.all([from.phase("connected", 25000), to.phase("connected", 25000)]);
  return `in ${Date.now() - t} ms`;
};

// ── the TURN server by itself ──
// A name each, as the number of places is limited by name.
let names = 0;
const uclient = (args) => docker("exec", `${P}-turn`, "sh", "-c", `timeout 2 turnutils_uclient -v -n 1 -m 1 -u t${++names} ${args} 198.51.100.10 2>&1 || true`);
// Ben's computer has two network cards. Only one is ever on.
const image = readFileSync(join(here, "../docker-compose.yml"), "utf8").match(/image: (\S+)/)[1];
const network = (on) => docker("run", "--rm", "--user", "0", "--cap-add", "NET_ADMIN", "--net", `container:${P}-a`, "--entrypoint", "sh", image, "-c",
  // Addresses come and go as well, as they do in real life: that is what a browser notices.
  `off() { ip addr flush dev $1; ip link set $1 down; }; on() { ip link set $1 up; ip addr replace $2.20/24 dev $1; ip route replace 198.51.100.10 via $2.10; }
   ${on === "a" ? "off eth2; on eth1 10.91.1" : "off eth1; on eth2 10.91.3"}`);
network("a");
await Promise.all([
  check("TURN refuses a wrong secret", async () => { const o = uclient(`-y -W ${"x".repeat(48)}`); if (!/401|Unauthorized|Cannot complete Allocation/i.test(o)) throw new Error(o.slice(-300)); }),
  ...["10.0.0.1", "192.168.1.47", "172.17.0.1", "127.0.0.1", "169.254.169.254", "203.0.113.7", "203.0.113.25"].map((ip) =>
    check(`TURN will not send to ${ip}`, async () => { const o = uclient(`-e ${ip} -W "$PHONE_TURN_SECRET"`); if (!/403|Forbidden/i.test(o)) throw new Error(o.slice(-300)); })),
  check("TURN over TLS: 1.2 and 1.3, nothing older", async () => {
    const o = docker("exec", `${P}-a`, "node", "-e", `
      const tls = require("node:tls"), go = (v) => new Promise((ok) => { const c = tls.connect({ host: "198.51.100.10", port: 5349, rejectUnauthorized: false, minVersion: v, maxVersion: v, ciphers: "DEFAULT@SECLEVEL=0" },
        () => { ok(c.getProtocol()); c.destroy(); }); c.on("error", () => ok("refused")); });
      Promise.all(["TLSv1.1", "TLSv1.2", "TLSv1.3"].map(go)).then((x) => console.log(x.join()));`).trim();
    if (o !== "refused,TLSv1.2,TLSv1.3") throw new Error(o); return o;
  }),
  ...["198.51.100.10", "203.0.113.8"].map((ip) =>
    check(`TURN may send to ${ip}`, async () => { const o = uclient(`-e ${ip} -W "$PHONE_TURN_SECRET"`); if (/403|Forbidden/i.test(o) || !/cb response received/.test(o)) throw new Error(o.slice(-300)); })),
]);

// ── calls ──
const [asha, near1] = await Promise.all([person("asha", 29110), person("ben", 29120)]);
let ben = near1;
await check("one network: connected", () => talk(ben, asha), true);
await check("one network: the sound goes direct, though there is a TURN server", async () => { await Promise.all([ben.route("Direct"), asha.route("Direct")]); return ben.pair(); });
await check("one network: both hear each other", both(ben, asha));
await ben.press("End call"); await asha.idle(); await ben.close();

ben = await person("ben", 29100);
await check("two networks: connected", () => talk(ben, asha), true);
await check("two networks: the sound goes through TURN", async () => { await Promise.all([ben.route("Relay"), asha.route("Relay")]); return ben.pair(); });
await check("two networks: both hear each other", both(ben, asha));

await ben.cut();
await check("Ben's line is lost: the sound goes on and he is back on the line", async () => { await ben.page.waitForTimeout(5000); await Promise.all([ben.phase("connected"), asha.phase("connected")]); return both(ben, asha)(); });

await Promise.all([ben.watch(), asha.watch()]);
network("a2"); await ben.cut();
const t = Date.now();
await check("Ben changes network mid-call: Asha sees Reconnecting, then Connected", async () => {
  await asha.page.waitForFunction(() => window.seen.length > 2, null, { timeout: 35000 });
  const seen = await asha.page.evaluate(() => window.seen);
  if (seen.map(([x]) => x).join() !== "connected,reconnecting,connected") throw new Error(JSON.stringify(seen));
  await Promise.all([asha.phase("connected"), ben.phase("connected")]);
  return `back ${((seen[2][1] - t) / 1000).toFixed(1)} s after the change`;
}, true);
await check("and both hear each other again", both(ben, asha));
await asha.press("End call");
await check("End call still ends it on both sides", () => Promise.all([asha.idle(), ben.idle()]).then(() => ""));

await talk(ben, asha); await ben.page.reload();
await check("Ben refreshes the page: Asha's call ends at once", async () => { const s = Date.now(); await asha.idle(4000); return `${Date.now() - s} ms`; });
await ben.close();

network("a");
ben = await person("ben", 29100, true);
await check("UDP to TURN not possible: connected over TCP", async () => { await talk(ben, asha); await ben.route("Relay"); const r = await ben.pair(); if (!r.startsWith("relay/tcp")) throw new Error(r); return r; }, true);
await check("over TCP: both hear each other", both(ben, asha));
await ben.press("End call");
await ben.close(); await asha.close();
console.log(`${results.filter(Boolean).length} of ${results.length} passed`);
process.exit(results.every(Boolean) ? 0 : 1);
