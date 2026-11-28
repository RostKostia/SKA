import { describe, expect, it } from "vitest";
import { googleButton, initials, roleLabel } from "./account";

describe("initials", () => {
  it("takes the first letters of the first two words", () => {
    expect(initials("Andreas Kostas")).toBe("AK");
    expect(initials("Maria Anna Petrou")).toBe("MA");
  });

  it("uses one letter for a single word, upper-cased", () => {
    expect(initials("andreas")).toBe("A");
  });

  it("falls back to a question mark for empty or blank names", () => {
    expect(initials("  ")).toBe("?");
    expect(initials("")).toBe("?");
  });
});

describe("roleLabel", () => {
  it("calls the admin the owner and everyone else a member", () => {
    expect(roleLabel("admin")).toBe("Owner");
    expect(roleLabel("user")).toBe("Member");
  });
});

describe("googleButton", () => {
  it("works when Google is configured, in any environment", () => {
    expect(googleButton(true, "development")).toBe("enabled");
    expect(googleButton(true, "production")).toBe("enabled");
  });

  it("is disabled in development and hidden in production when Google is not configured", () => {
    expect(googleButton(false, "development")).toBe("disabled");
    expect(googleButton(false, undefined)).toBe("disabled");
    expect(googleButton(false, "production")).toBe("hidden");
  });
});
