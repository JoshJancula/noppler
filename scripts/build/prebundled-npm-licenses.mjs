// Print the licenses of npm packages compiled into a prebundled package's
// published files. Angular's license file lists only the packages it bundles
// itself, so code a package already bundled (maplibre-gl ships its
// dependencies inside its dist files) would otherwise go uncredited.
//
//   node scripts/build/prebundled-npm-licenses.mjs <package>...
//
// Reads web/package-lock.json and web/node_modules. A package without a
// license file must state its license in a README section headed "License";
// otherwise this fails.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../web");
const lock = JSON.parse(fs.readFileSync(path.join(web, "package-lock.json"), "utf8")).packages;

// Resolve name from the package at dir the way Node does: nested first, then up.
const resolve = (name, dir) => {
  for (let d = dir; ; d = path.posix.dirname(d)) {
    const key = (d === "." || d === "" ? "" : d + "/") + "node_modules/" + name;
    if (lock[key]) return key;
    if (d === "." || d === "") return null;
    const up = d.lastIndexOf("/node_modules/");
    if (up < 0) d = ".";
    else d = d.slice(0, up + 1) + "x";
  }
};

// readmeLicense returns a Markdown README's "License" section, with its
// heading, or "" when there is none.
const readmeLicense = (text) => {
  const lines = text.split("\n");
  const start = lines.findIndex((l) => /^#{1,6}\s*licen[cs]e\b/i.test(l));
  if (start < 0) return "";
  const level = lines[start].match(/^#+/)[0].length;
  let end = lines.findIndex((l, i) => i > start && /^#+\s/.test(l) && l.match(/^#+/)[0].length <= level);
  if (end < 0) end = lines.length;
  return lines.slice(start, end).join("\n").trim();
};

const seen = new Map();
const walk = (key) => {
  for (const name of Object.keys(lock[key].dependencies ?? {})) {
    const dep = resolve(name, key);
    if (!dep) throw new Error(`${name}, needed by ${key}, is not in package-lock.json`);
    if (!seen.has(dep)) {
      seen.set(dep, name);
      walk(dep);
    }
  }
};

const roots = process.argv.slice(2);
if (!roots.length) {
  console.error("usage: prebundled-npm-licenses.mjs <package>...");
  process.exit(2);
}
for (const r of roots) {
  if (!lock["node_modules/" + r]) throw new Error(`${r} is not in package-lock.json`);
  walk("node_modules/" + r);
}
for (const [key, name] of [...seen].sort((a, b) => a[1].localeCompare(b[1]))) {
  const dir = path.join(web, key);
  const files = fs.readdirSync(dir).filter((f) => /^(licen[cs]e|copying|notice)/i.test(f)).sort();
  const texts = files.map((f) => fs.readFileSync(path.join(dir, f), "utf8").trim());
  if (!texts.length) {
    const readme = fs.readdirSync(dir).find((f) => /^readme(\.md)?$/i.test(f));
    const section = readme && readmeLicense(fs.readFileSync(path.join(dir, readme), "utf8"));
    if (!section) {
      console.error(`no license file for ${name} in ${dir}`);
      process.exit(1);
    }
    texts.push(section);
  }
  console.log(`Package: ${name}\nLicense: ${JSON.stringify(lock[key].license ?? "")}\nBundled in: ${roots.join(", ")}\n`);
  for (const t of texts) console.log(t + "\n");
  console.log("--------------------------------------------------------------------------------\n");
}
