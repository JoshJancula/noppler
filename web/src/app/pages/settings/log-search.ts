/** Escape text for safe insertion into HTML. */
export function escapeHtml(text: string): string {
  return text
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

export type LogHighlight = {
  html: string;
  count: number;
};

/** Build highlighted log HTML and count case-insensitive query matches. */
export function highlightLogMatches(
  text: string,
  query: string,
  activeIndex: number,
): LogHighlight {
  const needle = query.trim();
  if (!needle) {
    return { html: escapeHtml(text), count: 0 };
  }

  const lower = text.toLowerCase();
  const needleLower = needle.toLowerCase();
  let html = "";
  let from = 0;
  let count = 0;
  let idx = lower.indexOf(needleLower, from);

  while (idx !== -1) {
    html += escapeHtml(text.slice(from, idx));
    const match = text.slice(idx, idx + needle.length);
    const active = count === activeIndex;
    const cls = active ? "log-hit log-hit-active" : "log-hit";
    html += `<mark class="${cls}" data-hit="${count}">${escapeHtml(match)}</mark>`;
    count += 1;
    from = idx + needle.length;
    idx = lower.indexOf(needleLower, from);
  }

  html += escapeHtml(text.slice(from));
  return { html, count };
}

export function clampMatchIndex(index: number, count: number): number {
  if (count <= 0) {
    return 0;
  }
  if (index < 0) {
    return count - 1;
  }
  if (index >= count) {
    return 0;
  }
  return index;
}
