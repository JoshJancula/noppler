import { escapeHtml, LogHighlight } from "./log-search";

export type LogView = "readable" | "raw";

/** One key=value pair from a slog text line, with quotes already removed. */
export type LogField = { key: string; value: string };

/** Splits a slog TextHandler line into its fields, or returns null if it is not one. */
export function parseLogLine(line: string): LogField[] | null {
  const fields: LogField[] = [];
  let i = 0;
  while (i < line.length) {
    while (line[i] === " ") i++;
    if (i >= line.length) break;
    const eq = line.indexOf("=", i);
    if (eq <= i || line.slice(i, eq).includes(" ")) return null;
    const key = line.slice(i, eq);
    i = eq + 1;
    let value: string;
    if (line[i] === '"') {
      let end = i + 1;
      while (end < line.length && line[end] !== '"') end += line[end] === "\\" ? 2 : 1;
      if (end >= line.length) return null;
      value = unquote(line.slice(i, end + 1));
      i = end + 1;
    } else {
      const space = line.indexOf(" ", i);
      const end = space === -1 ? line.length : space;
      value = line.slice(i, end);
      i = end;
    }
    fields.push({ key, value });
  }
  return fields[0]?.key === "time" && fields[1]?.key === "level" ? fields : null;
}

// Go quotes with strconv.Quote, which JSON reads for everything slog writes in practice.
function unquote(quoted: string): string {
  try {
    return JSON.parse(quoted) as string;
  } catch {
    return quoted.slice(1, -1);
  }
}

type Segment = { text: string; cls?: string };

/**
 * Renders log text as readable rows: the time, a level badge, the event and
 * its fields, with a heading each time the day changes. Lines that are not
 * slog text, such as a panic trace, are shown as written. Search matches are
 * found in the text as displayed, so they line up with what the user sees.
 */
export function renderReadableLog(
  text: string,
  query: string,
  activeIndex: number,
  formatDay: (ymd: string) => string,
): LogHighlight {
  const marker = new Marker(query, activeIndex);
  let html = "";
  let day = "";
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const fields = parseLogLine(line);
    if (!fields) {
      html += `<div class="log-line log-line-raw">${marker.mark([{ text: line }])}</div>`;
      continue;
    }
    const [time, level, ...rest] = fields;
    const ymd = time.value.slice(0, 10);
    if (ymd !== day) {
      day = ymd;
      html += `<div class="log-day">${marker.mark([{ text: formatDay(ymd) }])}</div>`;
    }
    const lvl = level.value.toUpperCase();
    const body: Segment[] = [];
    for (const [n, f] of rest.entries()) {
      if (n > 0) body.push({ text: " " });
      if (n === 0 && f.key === "msg") {
        body.push({ text: f.value, cls: "log-event" });
      } else if (f.key === "msg") {
        body.push({ text: f.value, cls: "log-note" });
      } else {
        body.push({ text: f.key, cls: "log-key" }, { text: "=", cls: "log-eq" }, { text: f.value, cls: "log-val" });
      }
    }
    html +=
      `<div class="log-line log-lvl-${levelClass(lvl)}">` +
      `<span class="log-time">${marker.mark([{ text: clockTime(time.value) }])}</span>` +
      `<span class="log-level">${marker.mark([{ text: lvl }])}</span>` +
      `<span class="log-body">${marker.mark(body)}</span></div>`;
  }
  return { html, count: marker.count };
}

/** "2026-12-02T22:13:51.522-05:00" to "22:13:51.522", the clock time it was written at. */
function clockTime(stamp: string): string {
  const t = stamp.indexOf("T");
  if (t === -1) return stamp;
  const rest = stamp.slice(t + 1);
  const zone = rest.search(/[Z+-]/);
  return zone === -1 ? rest : rest.slice(0, zone);
}

function levelClass(level: string): string {
  if (level.startsWith("ERROR")) return "error";
  if (level.startsWith("WARN")) return "warn";
  if (level.startsWith("DEBUG")) return "debug";
  return "info";
}

/** Wraps case-insensitive query matches in <mark>, numbering them across calls. */
class Marker {
  count = 0;
  private readonly needle: string;

  constructor(
    query: string,
    private readonly activeIndex: number,
  ) {
    this.needle = query.trim().toLowerCase();
  }

  /** A match may span segments; each piece gets the same data-hit number. */
  mark(segments: Segment[]): string {
    const plain = segments.map((s) => s.text).join("");
    const hits: { start: number; end: number; n: number }[] = [];
    if (this.needle) {
      const lower = plain.toLowerCase();
      for (let i = lower.indexOf(this.needle); i !== -1; i = lower.indexOf(this.needle, i + this.needle.length)) {
        hits.push({ start: i, end: i + this.needle.length, n: this.count++ });
      }
    }
    let html = "";
    let offset = 0;
    for (const seg of segments) {
      const start = offset;
      const end = offset + seg.text.length;
      offset = end;
      let inner = "";
      let at = start;
      for (const hit of hits) {
        if (hit.end <= start || hit.start >= end) continue;
        const from = Math.max(hit.start, start);
        const to = Math.min(hit.end, end);
        inner += escapeHtml(plain.slice(at, from));
        const cls = hit.n === this.activeIndex ? "log-hit log-hit-active" : "log-hit";
        inner += `<mark class="${cls}" data-hit="${hit.n}">${escapeHtml(plain.slice(from, to))}</mark>`;
        at = to;
      }
      inner += escapeHtml(plain.slice(at, end));
      html += seg.cls ? `<span class="${seg.cls}">${inner}</span>` : inner;
    }
    return html;
  }
}
