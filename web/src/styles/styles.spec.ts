import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

function walk(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) {
      walk(p, out);
    } else if (/\.(scss|css|html)$/.test(name)) {
      out.push(p);
    }
  }
  return out;
}

describe("style invariants", () => {
  it("never uses native button.btn — CTAs are ion-button", () => {
    const appRoot = join(__dirname, "../app");
    const files = walk(appRoot).filter((f) => f.endsWith(".html"));
    // Exact class token "btn" or legacy "btn-*" — not "segment-btn" / "n-btn-*".
    const bannedNativeBtn = /<button\b[^>]*\bclass\s*=\s*["'][^"']*(?:^|[\s"'])btn(?:[\s"']|$)/i;
    const bannedLegacy = /(?:^|[\s"'])btn-(?:primary|ghost|danger|icon|more|tone)\b/;
    for (const file of files) {
      const text = readFileSync(file, "utf8");
      expect(bannedNativeBtn.test(text), file).toBe(false);
      expect(bannedLegacy.test(text), file).toBe(false);
    }
  });

  it("never put an accent edge on one side of a card", () => {
    const root = join(__dirname, "..");
    const files = walk(root);
    const bad = /border-(left|inline-start)\s*:\s*[^;]*(solid|dashed).{0,40}(#[0-9a-fA-F]{3,8}|rgb|hsl|var\(--)/;
    for (const file of files) {
      const text = readFileSync(file, "utf8");
      expect(bad.test(text), file).toBe(false);
    }
  });

  const styleRoot = join(__dirname);
  const sheets = () =>
    readdirSync(styleRoot).filter((n) => n.endsWith(".scss") && n !== "_tokens.scss");

  it("keeps literal colours in _tokens.scss only", () => {
    const literal = /#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(/;
    for (const name of sheets()) {
      const text = readFileSync(join(styleRoot, name), "utf8").replace(/\/\*[\s\S]*?\*\/|\/\/.*$/gm, "");
      expect(literal.test(text), name).toBe(false);
    }
  });

  it("never fixes layout width in px (the window is resizable)", () => {
    const fixed = /(?:^|[\s;{])(?:min-|max-)?width\s*:\s*(?!1px)\d+(?:\.\d+)?px/m;
    for (const name of sheets()) {
      const text = readFileSync(join(styleRoot, name), "utf8");
      expect(fixed.test(text), name).toBe(false);
    }
  });

  it("defines every semantic token for both themes", () => {
    const text = readFileSync(join(styleRoot, "_tokens.scss"), "utf8");
    const block = (start: RegExp) => {
      const m = start.exec(text);
      expect(m).not.toBeNull();
      const from = m!.index;
      return text.slice(from, text.indexOf("\n}", from));
    };
    const names = (b: string) => new Set([...b.matchAll(/(--n-[a-z0-9-]+)\s*:/g)].map((x) => x[1]));
    const light = names(block(/:root,\n\[data-theme="light"\] \{\n  --n-canvas/));
    const dark = names(block(/\n\n\[data-theme="dark"\] \{\n  --n-canvas/));
    for (const token of light) expect(dark.has(token), `dark missing ${token}`).toBe(true);
    for (const token of dark) expect(light.has(token), `light missing ${token}`).toBe(true);
  });
});
