import { describe, expect, it } from "vitest";
import type { ImportResult } from "./api/types";
import { previewNotice, readStoredPreview, toStoredPreview } from "./importPreview";

const tab = (tab: string, counts: Partial<Record<"add" | "update" | "unchanged" | "skip" | "errors", number>> = {}) => ({
  tab,
  add: 0,
  update: 0,
  unchanged: 0,
  skip: 0,
  errors: 0,
  ...counts,
});

const result = (over: Partial<ImportResult>): ImportResult => ({
  url: "https://docs.google.com/x",
  ready: false,
  applied: false,
  results_written: true,
  tabs: [],
  rows: [],
  ...over,
});

describe("import preview", () => {
  it("keeps the token only when the preview can be imported", () => {
    const ready = toStoredPreview(result({ ready: true, preview_token: "tok", tabs: [tab("Payments", { add: 2 })] }));
    expect(ready.token).toBe("tok");
    const blocked = toStoredPreview(result({ ready: false, preview_token: "tok", tabs: [tab("Payments", { errors: 1 })] }));
    expect(blocked.token).toBeUndefined();
  });

  it("keeps the first errors and counts the rest", () => {
    const rows = Array.from({ length: 11 }, (_, i) => ({ tab: "Payments", row: i + 2, action: "error" as const, message: `bad ${i}` }));
    const stored = toStoredPreview(result({ rows: [...rows, { tab: "Payments", row: 20, action: "add" }] }));
    expect(stored.errors).toHaveLength(8);
    expect(stored.errors[0]).toEqual({ tab: "Payments", row: 2, message: "bad 0" });
    expect(stored.moreErrors).toBe(3);
  });

  it("reads back only what it wrote", () => {
    const stored = toStoredPreview(result({ ready: true, preview_token: "t", tabs: [tab("Cash flows", { add: 1 })] }));
    expect(readStoredPreview(JSON.stringify(stored))).toEqual(stored);
    expect(readStoredPreview(undefined)).toBeNull();
    expect(readStoredPreview("not json")).toBeNull();
    expect(readStoredPreview(JSON.stringify({ ready: "yes" }))).toBeNull();
  });

  it("says what happened in one line", () => {
    expect(previewNotice(result({ ready: true, tabs: [tab("A", { add: 3 }), tab("B", { update: 1 })] }))).toBe(
      "Preview ready: 3 to add, 1 to update. Check it below, then import.",
    );
    expect(previewNotice(result({ tabs: [tab("A", { add: 3, errors: 1 })] }))).toMatch(/^1 row has an error\. They're marked in the sheet/);
    expect(previewNotice(result({ tabs: [tab("A", { errors: 2 })] }), "file")).toBe(
      "2 rows have errors. They're listed below. Fix them in the file, then drop it again.",
    );
    expect(previewNotice(result({ tabs: [tab("A", { skip: 4 })] }))).toBe("Nothing new to import: every row is already in Kerdos.");
    expect(previewNotice(result({ applied: true, ready: true, tabs: [tab("A", { add: 3, update: 2 })] }))).toBe("Imported: 3 added, 2 updated.");
  });
});
