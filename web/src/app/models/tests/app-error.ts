import { describe, expect, it } from "vitest";
import { appErrorFromUnknown } from "../app-error";

describe("appErrorFromUnknown", () => {
  it("keeps Error message and stack", () => {
    const err = new Error("boom");
    const payload = appErrorFromUnknown(err, { operation: "Process" });
    expect(payload.message).toBe("boom");
    expect(payload.operation).toBe("Process");
    expect(payload.cause).toContain("Error");
  });
});
