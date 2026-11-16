// Visual matrix: themes x widths x screens, with a mocked Wails bridge.
// Usage: PLAYWRIGHT_DIR=<dir containing node_modules/playwright-core> node ui-shots.mjs <built browser dir> <out dir> <port>
// Build first with Node >= 22.22: (cd web && npx ng build --output-path <tmp>/build)
import { createRequire } from "node:module";
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
const require = createRequire((process.env.PLAYWRIGHT_DIR || process.cwd()) + "/");
const { chromium } = require("playwright-core");
const [,, dir, out, port] = process.argv;
fs.mkdirSync(out, { recursive: true });
const types = { ".html":"text/html", ".js":"text/javascript", ".css":"text/css", ".woff2":"font/woff2", ".json":"application/json", ".svg":"image/svg+xml" };
const srv = http.createServer((req, res) => {
  let p = path.join(dir, decodeURIComponent(req.url.split("?")[0]));
  if (!fs.existsSync(p) || fs.statSync(p).isDirectory()) p = path.join(dir, "index.html");
  res.writeHead(200, { "content-type": types[path.extname(p)] || "application/octet-stream" });
  fs.createReadStream(p).pipe(res);
}).listen(+port);
const mock = () => {
  const files = [{Input:"/Users/me/IMG_5045.mov",Output:""},{Input:"/Users/me/IMG_9605.HEIC",Output:""}];
  const g = (c, items) => ({Category:c, Items:items});
  const res = (i, f) => ({Input:i, Output:"", Format:f, HasLocation:true, Verified:false, Groups:[
    g("device",[{Label:"com.apple.quicktime.make",Value:"Apple"},{Label:"com.apple.quicktime.model",Value:"iPhone 15"}]),
    g("time",[{Label:"creationdate",Value:"2026-10-31T13:29:48-0500"}])]});
  const hist = [1,2,3].map(n => ({ID:"h"+n,Input:"/Users/me/IMG_960"+n+".HEIC",Output:"",Action:"inspect",Mode:"",Strategy:"",Kind:"Image",FinishedAt:new Date().toISOString(),DurationMs:5,Items:17,Location:1,Device:7,Time:7,Other:2}));
  const ok = async () => {};
  window.go = { desktop: { Service: {
    SelectFiles: async () => files, AddFiles: async () => files, ClearFiles: ok, RemoveFile: async () => files.slice(1),
    SelectFileOutput: async () => "/x", ClearFileOutput: ok, SelectInput: async () => "", SelectOutput: async () => "",
    Process: async () => "", Run: async () => ({Output:"", DidDoppler:false, DidScrub:false, InspectOnly:true, ScrubResults:[res(files[0].Input,"MOV"),res(files[1].Input,"HEIC")]}),
    RunFile: async () => ({}), SelectScrubInputs: async () => [], Scrub: async () => [], ScrubFile: async () => ({}), Cancel: ok,
    ListHistory: async () => hist, ClearHistory: ok, DeleteHistory: ok, RevealPath: ok, ReuseInput: ok,
    Doctor: async () => ({OK:true,Mode:"host",DockerOK:true,ImageOK:true,FFmpegOK:true}), ExportLogs: async () => "", ReadLogs: async () => "line one\nline two\n".repeat(30),
    RevealLogDir: ok, GetVersion: async () => "dev-1", Platform: async () => "darwin", LogDir: async () => "/x" } } };
};
const browser = await chromium.launch();
const sizes = [[880,640],[1100,760],[1440,900],[1920,1080]];
for (const theme of ["light","dark"]) for (const [w,h] of sizes) {
  const ctx = await browser.newContext({ viewport:{width:w,height:h} });
  await ctx.addInitScript(mock);
  await ctx.addInitScript(t => localStorage.setItem("noppler.theme", t), theme);
  const page = await ctx.newPage();
  const tag = `${theme}-${w}`;
  await page.goto(`http://localhost:${port}/process`); await page.waitForTimeout(700);
  await page.screenshot({ path:`${out}/${tag}-1-empty.png` });
  await page.locator(".sc-drop").click(); await page.waitForTimeout(500);
  await page.screenshot({ path:`${out}/${tag}-2-files.png` });
  await page.locator(".mode-option").first().click();
  await page.locator(".btn-primary").first().click(); await page.waitForTimeout(900);
  await page.screenshot({ path:`${out}/${tag}-3-results.png` });
  await page.goto(`http://localhost:${port}/settings`); await page.waitForTimeout(600);
  await page.screenshot({ path:`${out}/${tag}-4-settings.png` });
  await ctx.close();
}
await browser.close(); srv.close();
