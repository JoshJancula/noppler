import { TestBed } from "@angular/core/testing";
import { provideIonicAngular } from "@ionic/angular";
import { provideTranslateService } from "@ngx-translate/core";
import { describe, expect, it, vi } from "vitest";
import { ApiService } from "../../../services/api.service";
import { AddressLookupComponent } from "../address-lookup.component";

async function setup(lookup: ReturnType<typeof vi.fn>, mapClosed = false) {
  const backend = { LookupAddress: lookup };
  TestBed.configureTestingModule({
    imports: [AddressLookupComponent],
    providers: [
      provideIonicAngular({ mode: "ios" }),
      provideTranslateService({ fallbackLang: "en", lang: "en" }),
      { provide: ApiService, useValue: { backend } },
    ],
  });
  const fixture = TestBed.createComponent(AddressLookupComponent);
  fixture.componentRef.setInput("coord", { lat: 39.7684, lon: -86.1581 });
  fixture.componentRef.setInput("mapClosed", mapClosed);
  fixture.detectChanges();
  await fixture.whenStable();
  const el = fixture.nativeElement as HTMLElement;
  const settle = async () => {
    await vi.waitFor(() => expect(fixture.componentInstance.state().kind).not.toBe("loading"));
    fixture.detectChanges();
    await fixture.whenStable();
  };
  const button = () => el.querySelector<HTMLElement>("ion-button");
  return { cmp: fixture.componentInstance, el, settle, button };
}

describe("AddressLookupComponent", () => {
  it("sends nothing until clicked, says what it sends, then shows the address with its credit", async () => {
    const lookup = vi.fn().mockResolvedValue({ Found: true, Lines: ["1 Monument Circle", "Indianapolis, IN 46204", "United States"] });
    const t = await setup(lookup);
    expect(lookup).not.toHaveBeenCalled();
    expect(t.el.textContent).toContain("scrub.address.disclosure");
    t.button()!.click();
    await t.settle();
    expect(lookup).toHaveBeenCalledWith(39.7684, -86.1581);
    const lines = [...t.el.querySelectorAll(".sc-address-lines span")].map((e) => e.textContent);
    expect(lines).toEqual(["1 Monument Circle", "Indianapolis, IN 46204", "United States"]);
    expect(t.el.textContent).toContain("scrub.address.credit");
    expect(t.button()).toBeNull();
  });

  it("says what the closed map would send, before and after the lookup", async () => {
    const t = await setup(vi.fn().mockResolvedValue({ Found: true, Lines: ["Somewhere"] }), true);
    expect(t.el.textContent).toContain("scrub.address.disclosure_map");
    expect(t.el.textContent).not.toContain("scrub.map.before");
    t.button()!.click();
    await t.settle();
    expect(t.el.textContent).toContain("scrub.map.before");
  });

  it("says when no address is near", async () => {
    const t = await setup(vi.fn().mockResolvedValue({ Found: false, Lines: [] }));
    t.button()!.click();
    await t.settle();
    expect(t.el.textContent).toContain("scrub.address.none");
  });

  it("shows the error and lets the user try again", async () => {
    const lookup = vi
      .fn()
      .mockRejectedValueOnce(new Error("The address couldn't be looked up."))
      .mockResolvedValueOnce({ Found: true, Lines: ["Somewhere"] });
    const t = await setup(lookup);
    t.button()!.click();
    await t.settle();
    expect(t.el.querySelector("[role=alert]")?.textContent).toContain("couldn't be looked up");
    t.button()!.click();
    await t.settle();
    expect(lookup).toHaveBeenCalledTimes(2);
    expect(t.el.querySelector(".sc-address-lines")?.textContent).toContain("Somewhere");
  });
});
