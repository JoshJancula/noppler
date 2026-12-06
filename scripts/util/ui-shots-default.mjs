// Default scenario for ui-shots.mjs: empty, files, results, settings.
// `mock` runs in the page before the app and replaces window.go.desktop.Service
// (interface: web/src/app/models/bridge.ts). Unlisted methods resolve to
// undefined. For a new feature, copy this file, mock its bridge calls with
// content at real sizes (full-size photos, long names), and drive the UI to
// each state, including the pending one.
export const mock = () => {
  const files = [{ Input: "/Users/me/IMG_5045.mov", Output: "" }, { Input: "/Users/me/IMG_9605.HEIC", Output: "" }];
  const group = (Category, Items) => ({ Category, Items });
  const result = (Input, Format) => ({
    Input, Output: "", Format, HasLocation: true, Verified: false,
    Groups: [
      group("device", [{ Label: "com.apple.quicktime.make", Value: "Apple" }, { Label: "com.apple.quicktime.model", Value: "iPhone 15" }]),
      group("time", [{ Label: "creationdate", Value: "2026-10-31T13:29:48-0500" }]),
    ],
  });
  const ok = async () => {};
  const service = {
    SelectFiles: async () => files, AddFiles: async () => files, RemoveFile: async () => files.slice(1),
    Run: async () => ({ Output: "", DidDoppler: false, DidScrub: false, InspectOnly: true, ScrubResults: [result(files[0].Input, "MOV"), result(files[1].Input, "HEIC")] }),
    ListHistory: async () => [], ReadLogs: async () => "line one\nline two\n".repeat(30),
    GetVersion: async () => "dev-1", Platform: async () => "darwin",
  };
  window.go = { desktop: { Service: new Proxy(service, { get: (t, k) => (k in t ? t[k] : ok) }) } };
  window.runtime = { EventsOn: () => () => {} };
};

export const run = async (page, shot, baseUrl) => {
  await page.goto(`${baseUrl}/process`);
  await shot("1-empty");
  await page.locator(".sc-drop").click();
  await shot("2-files");
  await page.locator(".mode-option").first().click();
  await page.locator("ion-button[color=primary]:not([disabled])").last().click();
  await page.locator(".rc-row, .sc-results").first().waitFor({ timeout: 8000 }).catch(() => {});
  await shot("3-results");
  await page.goto(`${baseUrl}/settings`);
  await shot("4-settings");
};
