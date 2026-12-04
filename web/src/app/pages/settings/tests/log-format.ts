import { describe, expect, it } from "vitest";
import { parseLogLine, renderReadableLog } from "../log-format";

const day = (ymd: string) => `day ${ymd}`;
const line = (rest: string, time = "2026-12-02T22:13:52.316-05:00") =>
  `time=${time} level=INFO ${rest}`;

describe("parseLogLine", () => {
  it("splits slog text into fields and unquotes values", () => {
    expect(parseLogLine(line('msg=pipeline stage=remux msg="remuxing \\"a\\" video"'))).toEqual([
      { key: "time", value: "2026-12-02T22:13:52.316-05:00" },
      { key: "level", value: "INFO" },
      { key: "msg", value: "pipeline" },
      { key: "stage", value: "remux" },
      { key: "msg", value: 'remuxing "a" video' },
    ]);
  });

  it("rejects lines that are not slog text", () => {
    expect(parseLogLine("goroutine 1 [running]:")).toBeNull();
    expect(parseLogLine("level=INFO time=x")).toBeNull();
    expect(parseLogLine(line('msg="unterminated'))).toBeNull();
  });
});

describe("renderReadableLog", () => {
  it("shows the clock time, level, event and fields", () => {
    const { html } = renderReadableLog(line("msg=probe duration_sec=3"), "", -1, day);
    expect(html).toContain('<div class="log-day">day 2026-12-02</div>');
    expect(html).toContain('<span class="log-time">22:13:52.316</span>');
    expect(html).toContain('<span class="log-level">INFO</span>');
    expect(html).toContain('<span class="log-event">probe</span>');
    expect(html).toContain('<span class="log-key">duration_sec</span>');
    expect(html).toContain('<span class="log-val">3</span>');
  });

  it("adds a day heading only when the day changes", () => {
    const text = [
      line("msg=a"),
      line("msg=b", "2026-12-02T23:00:00.000-05:00"),
      line("msg=c", "2026-12-03T01:00:00.000-05:00"),
    ].join("\n");
    const { html } = renderReadableLog(text, "", -1, day);
    expect(html.match(/class="log-day"/g)).toHaveLength(2);
  });

  it("marks warning and error lines and escapes raw lines", () => {
    const text = [
      "time=2026-12-02T22:00:00Z level=ERROR msg=failed",
      "time=2026-12-02T22:00:01Z level=WARN msg=slow",
      "panic: <boom>",
    ].join("\n");
    const { html } = renderReadableLog(text, "", -1, day);
    expect(html).toContain("log-lvl-error");
    expect(html).toContain("log-lvl-warn");
    expect(html).toContain('<div class="log-line log-line-raw">panic: &lt;boom&gt;</div>');
  });

  it("finds matches across a field's key and value", () => {
    const text = [line("msg=pipeline stage=dsp"), line("msg=pipeline stage=done")].join("\n");
    const { html, count } = renderReadableLog(text, "stage=d", 1, day);
    expect(count).toBe(2);
    expect(html).toContain('<mark class="log-hit" data-hit="0">stage</mark>');
    expect(html).toContain('<mark class="log-hit log-hit-active" data-hit="1">d</mark>');
  });
});
