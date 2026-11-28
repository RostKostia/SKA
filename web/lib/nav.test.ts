import { describe, expect, it } from "vitest";
import { ACCOUNT_HREF, NAV_ITEMS, TEAM_ITEM } from "./nav";

describe("navigation", () => {
  it("has unique hrefs", () => {
    const hrefs = NAV_ITEMS.map((item) => item.href);
    expect(new Set(hrefs).size).toBe(hrefs.length);
  });

  it("labels the debtors page Receivables", () => {
    expect(NAV_ITEMS.find((item) => item.href === "/debtors")?.label).toBe("Receivables");
  });

  it("has no Chat item: chats open from an invoice's Remind button", () => {
    expect(NAV_ITEMS.some((item) => item.href.includes("chat") || item.label === "Chat")).toBe(false);
  });

  it("keeps the account page out of the main nav", () => {
    expect(NAV_ITEMS.some((item) => item.href === ACCOUNT_HREF)).toBe(false);
  });

  it("puts the Estimate right after the Forecast, under its own name", () => {
    const i = NAV_ITEMS.findIndex((item) => item.href === "/forecast");
    expect(NAV_ITEMS[i + 1]).toMatchObject({ href: "/estimate", label: "Estimate" });
  });

  it("keeps the owner-only team page out of the shared list", () => {
    expect(NAV_ITEMS.some((item) => item.href === TEAM_ITEM.href)).toBe(false);
  });
});
