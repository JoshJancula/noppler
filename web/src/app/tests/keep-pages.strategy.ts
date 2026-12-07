import { ActivatedRouteSnapshot, DetachedRouteHandle } from "@angular/router";
import { describe, expect, it } from "vitest";
import { KeepPagesStrategy } from "../keep-pages.strategy";

function route(path: string, keep = false): ActivatedRouteSnapshot {
  return { routeConfig: { path, data: keep ? { keep: true } : undefined } } as unknown as ActivatedRouteSnapshot;
}

describe("KeepPagesStrategy", () => {
  it("keeps marked pages to reattach and lets others go", () => {
    const s = new KeepPagesStrategy();
    const handle = {} as DetachedRouteHandle;
    expect(s.shouldDetach(route("process", true))).toBe(true);
    expect(s.shouldDetach(route("settings"))).toBe(false);

    expect(s.shouldAttach(route("process", true))).toBe(false);
    s.store(route("process", true), handle);
    expect(s.shouldAttach(route("process", true))).toBe(true);
    expect(s.retrieve(route("process", true))).toBe(handle);
    expect(s.retrieve(route("settings"))).toBeNull();

    s.store(route("process", true), null);
    expect(s.shouldAttach(route("process", true))).toBe(false);
  });
});
