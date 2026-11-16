import { describe, expect, it } from "vitest";
import {
  clampMatchIndex,
  escapeHtml,
  highlightLogMatches,
} from "../log-search";

describe("log search highlighting", () => {
  it("escapes HTML entities", () => {
    expect(escapeHtml(`a <b> & "c"`)).toBe("a &lt;b&gt; &amp; &quot;c&quot;");
  });

  it("returns plain escaped text when query is empty", () => {
    const out = highlightLogMatches("hello <world>", "  ", 0);
    expect(out.count).toBe(0);
    expect(out.html).toBe("hello &lt;world&gt;");
  });

  it("highlights case-insensitive matches and marks the active one", () => {
    const out = highlightLogMatches("Percent percent PERCENT", "percent", 1);
    expect(out.count).toBe(3);
    expect(out.html).toContain('class="log-hit" data-hit="0">Percent</mark>');
    expect(out.html).toContain(
      'class="log-hit log-hit-active" data-hit="1">percent</mark>',
    );
    expect(out.html).toContain('class="log-hit" data-hit="2">PERCENT</mark>');
  });

  it("clamps match index for wrap-around navigation", () => {
    expect(clampMatchIndex(0, 0)).toBe(0);
    expect(clampMatchIndex(5, 3)).toBe(0);
    expect(clampMatchIndex(-1, 3)).toBe(2);
    expect(clampMatchIndex(1, 3)).toBe(1);
  });
});
