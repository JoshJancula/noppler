import { beforeEach, describe, expect, it } from "vitest";
import { ThemeService } from "../theme.service";

describe("ThemeService", () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.removeAttribute("data-theme");
  });

  it("applies light preference", () => {
    const theme = new ThemeService();
    theme.init();
    theme.setPreference("light");
    expect(theme.preference()).toBe("light");
    expect(document.documentElement.getAttribute("data-theme")).toBe("light");
  });

  it("persists preference", () => {
    const theme = new ThemeService();
    theme.setPreference("dark");
    expect(localStorage.getItem("noppler.theme")).toBe("dark");
  });
});
