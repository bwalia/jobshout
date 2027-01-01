// Runs in a container that stands for one person's computer: a browser, and
// localhost ports that lead to the test's API and web page, so that the page
// counts as secure and may use the microphone. POST /cut kills the page's
// connections without a goodbye, as losing the network does.
import http from "node:http";
import net from "node:net";
import { createRequire } from "node:module";
const { chromium } = createRequire("/web/package.json")("@playwright/test");

const open = new Set();
let down = false;
for (const port of process.env.PORTS.split(",").map(Number)) {
  net.createServer((page) => {
    if (down) return void page.destroy();
    const far = net.connect(port, "host.docker.internal");
    open.add(page);
    const end = () => { open.delete(page); page.destroy(); far.destroy(); };
    page.on("error", end).on("close", end); far.on("error", end).on("close", end);
    page.pipe(far).pipe(page);
  }).listen(port, "127.0.0.1");
}
const server = await chromium.launchServer({
  host: "0.0.0.0", port: 9000, wsPath: "/browser",
  args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream", `--use-file-for-fake-audio-capture=/sound/${process.env.MIC}.wav`, "--autoplay-policy=no-user-gesture-required"],
});
http.createServer((q, r) => {
  if (q.url === "/cut") { down = true; open.forEach((s) => s.destroy()); setTimeout(() => (down = false), 1500); }
  r.end("ok");
}).listen(9001);
console.log("ready", server.wsEndpoint());
