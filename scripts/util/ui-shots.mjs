// Screenshot the built Angular app against a mocked Wails bridge, in both
// themes at 880, 1100, 1440 and 1920 wide, and flag overlays that do not fit.
//
// Usage: node scripts/util/ui-shots.mjs [out-dir] [options]
//   out-dir            default local/ui-shots
//   --app <dir>        built browser output (default desktop/assets/build/browser)
//   --build            build web/ into <out-dir>/.build first (Node >= 22.22)
//   --scenario <file>  module exporting `mock` (function run in the page before
//                      the app) and `run(page, shot, baseUrl)`; default
//                      ui-shots-default.mjs
//   --themes a,b       default light,dark
//   --widths 880,...   default 880,1100,1440,1920
//   --browser <name>   chromium (default) or webkit, the engine the macOS
//                      desktop app uses
//   --csp <policy>     send this Content-Security-Policy, for example the
//                      desktop app's (desktop.ContentSecurityPolicy)
//
// Needs playwright-core (Apache-2.0, no dependencies). It is not a web/
// dependency: set PLAYWRIGHT_DIR to a directory whose node_modules holds it, or
// install it somewhere outside the repo. Set CHROME to use a specific browser
// and CHROME_ARGS to pass it flags.
//
// Viewports use real window heights, so a dialog taller than the window is cut
// off in the shot, as it is for users. `shot(name)` captures the viewport and
// warns about any dialog or overlay panel that overflows it.
import { createRequire } from "node:module";
import { execFileSync } from "node:child_process";
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "../..");
const args = process.argv.slice(2);
const flag = (name) => {
  const i = args.indexOf(name);
  return i < 0 ? undefined : args.splice(i, 2)[1];
};
const build = args.includes("--build");
if (build) args.splice(args.indexOf("--build"), 1);
const appOpt = flag("--app");
const scenarioOpt = flag("--scenario");
const themes = (flag("--themes") ?? "light,dark").split(",");
const widths = (flag("--widths") ?? "880,1100,1440,1920").split(",").map(Number);
const csp = flag("--csp");
const browserName = flag("--browser") ?? "chromium";
const out = path.resolve(args[0] ?? path.join(root, "local/ui-shots"));
const heights = { 880: 640, 1100: 760, 1440: 900, 1920: 1080 };

let appDir = path.resolve(appOpt ?? path.join(root, "desktop/assets/build/browser"));
if (build) {
  appDir = path.join(out, ".build");
  execFileSync("npx", ["ng", "build", "--output-path", appDir], { cwd: path.join(root, "web"), stdio: "inherit" });
  if (fs.existsSync(path.join(appDir, "browser"))) appDir = path.join(appDir, "browser");
}
if (!fs.existsSync(path.join(appDir, "index.html"))) {
  console.error(`No built app at ${appDir}. Pass --app <dir> or --build.`);
  process.exit(2);
}

let engine;
try {
  const modules = process.env.PLAYWRIGHT_DIR ?? path.join(root, "web");
  engine = createRequire(modules + "/")("playwright-core")[browserName];
} catch {
  console.error("playwright-core not found. Set PLAYWRIGHT_DIR to a directory whose node_modules contains it.");
  process.exit(2);
}

const scenario = await import(pathToFileURL(path.resolve(scenarioOpt ?? path.join(here, "ui-shots-default.mjs"))));
fs.mkdirSync(out, { recursive: true });

const types = { ".mp4": "video/mp4", ".html": "text/html", ".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css", ".json": "application/json", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".png": "image/png", ".ico": "image/x-icon" };
const server = http.createServer((req, res) => {
  let p = path.join(appDir, decodeURIComponent(req.url.split("?")[0]));
  if (!fs.existsSync(p) || fs.statSync(p).isDirectory()) p = path.join(appDir, "index.html");
  res.setHeader("content-type", types[path.extname(p)] ?? "application/octet-stream");
  if (csp) res.setHeader("content-security-policy", csp);
  // Ranges let a scenario's video seek, as the desktop media handler does.
  const size = fs.statSync(p).size;
  const range = /^bytes=(\d*)-(\d*)$/.exec(req.headers.range ?? "");
  if (range) {
    const start = range[1] ? Number(range[1]) : size - Number(range[2]);
    const end = range[1] && range[2] ? Math.min(Number(range[2]), size - 1) : size - 1;
    res.writeHead(206, { "content-range": `bytes ${start}-${end}/${size}`, "content-length": end - start + 1, "accept-ranges": "bytes" });
    fs.createReadStream(p, { start, end }).pipe(res);
    return;
  }
  res.setHeader("accept-ranges", "bytes");
  fs.createReadStream(p).pipe(res);
}).listen(0);
const baseUrl = `http://localhost:${server.address().port}`;

// Panels that must sit inside the viewport. Backdrops and hosts are excluded.
const OVERLAY = "ion-modal .modal-wrapper, [role=dialog], [aria-modal=true], .re-viewer, .cdk-overlay-pane";
const overflow = (selector) =>
  [...document.querySelectorAll(selector)].flatMap((el) => {
    const r = el.getBoundingClientRect();
    if (!r.width || !r.height || getComputedStyle(el).visibility === "hidden") return [];
    const bad = r.top < -1 || r.left < -1 || r.bottom > innerHeight + 1 || r.right > innerWidth + 1;
    return bad ? [`${el.tagName.toLowerCase()}.${[...el.classList].join(".")} ${Math.round(r.width)}x${Math.round(r.height)} at ${Math.round(r.left)},${Math.round(r.top)} in ${innerWidth}x${innerHeight}`] : [];
  });

// CHROME_ARGS adds browser flags, for example --use-angle=metal so WebGL
// (the location map) renders on the GPU instead of slowly in software.
if (!engine) {
  console.error(`Unknown --browser ${browserName}; use chromium or webkit.`);
  process.exit(2);
}
const browser = await engine.launch({
  executablePath: (browserName === "chromium" && process.env.CHROME) || undefined,
  args: (process.env.CHROME_ARGS ?? "").split(" ").filter(Boolean),
});
let warnings = 0;
for (const theme of themes) {
  for (const w of widths) {
    const ctx = await browser.newContext({ viewport: { width: w, height: heights[w] ?? Math.round((w * 9) / 16) }, colorScheme: theme });
    const page = await ctx.newPage();
    page.on("pageerror", (e) => console.log(`pageerror ${theme}-${w}: ${e.message}`));
    await page.addInitScript(scenario.mock);
    await page.addInitScript((t) => localStorage.setItem("noppler.theme", t), theme);
    const shot = async (name) => {
      await page.waitForTimeout(250);
      const tag = `${name}-${theme}-${w}`;
      await page.screenshot({ path: path.join(out, `${tag}.png`) });
      for (const msg of await page.evaluate(overflow, OVERLAY)) {
        warnings++;
        console.log(`OVERFLOW ${tag}: ${msg}`);
      }
    };
    await scenario.run(page, shot, baseUrl);
    await ctx.close();
  }
}
await browser.close();
server.close();
console.log(`Wrote shots to ${out}${warnings ? `; ${warnings} overflow warning(s)` : ""}. Look at them before reporting done.`);
