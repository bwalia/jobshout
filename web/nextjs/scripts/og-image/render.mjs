// Renders og-image.html to public/og-image.png (1200x630).
//
//   1. Serve web/nextjs/public at some origin, e.g.
//        python3 -m http.server 8765 --bind 127.0.0.1 --directory public
//      (or run `npm run dev`, which serves it at http://localhost:3000)
//   2. node scripts/og-image/render.mjs http://127.0.0.1:8765
//
// The template loads /landing/*.css and /brand/* from that origin, so the card
// always uses the landing page's current tokens and fonts.
import { chromium } from "playwright";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import path from "node:path";

const here = path.dirname(fileURLToPath(import.meta.url));
const origin = (process.argv[2] || "http://localhost:3000").replace(/\/$/, "");
const out = path.resolve(here, "../../public/og-image.png");

const html = (await readFile(path.join(here, "og-image.html"), "utf8")).replace(
  "<head>",
  `<head><base href="${origin}/">`
);
const browser = await chromium.launch(
  process.env.PW_EXE ? { executablePath: process.env.PW_EXE } : {}
);
const page = await browser.newPage({ viewport: { width: 1200, height: 630 }, deviceScaleFactor: 1 });
await page.setContent(html, { waitUntil: "networkidle" });
await page.evaluate(() => document.fonts.ready);
await page.screenshot({ path: out, type: "png" });
await browser.close();
console.log(`wrote ${out}`);
