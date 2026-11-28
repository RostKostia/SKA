import type { ImportResult, ImportTabSummary } from "./api/types";

// The last import preview, kept for the account page in a short-lived httpOnly cookie
// (IMPORT_PREVIEW_COOKIE, path /account). It holds the counts, the first errors and the
// preview token that "Import" sends back.
export type StoredPreview = {
  token?: string;
  ready: boolean;
  written: boolean;
  tabs: ImportTabSummary[];
  errors: { tab: string; row: number; message: string }[];
  moreErrors: number;
};

const MAX_ERRORS = 8;

export function toStoredPreview(result: ImportResult): StoredPreview {
  const errors = result.rows.filter((r) => r.action === "error");
  return {
    token: result.ready ? result.preview_token : undefined,
    ready: result.ready,
    written: result.results_written,
    tabs: result.tabs,
    errors: errors.slice(0, MAX_ERRORS).map((r) => ({ tab: r.tab, row: r.row, message: (r.message ?? "").slice(0, 200) })),
    moreErrors: Math.max(0, errors.length - MAX_ERRORS),
  };
}

export function readStoredPreview(raw: string | undefined): StoredPreview | null {
  if (!raw) return null;
  try {
    const p = JSON.parse(raw);
    if (typeof p?.ready !== "boolean" || !Array.isArray(p?.tabs) || !Array.isArray(p?.errors)) return null;
    return p as StoredPreview;
  } catch {
    return null;
  }
}

// One line for the notice after a preview or an import. source: where the rows came from.
export function previewNotice(result: ImportResult, source: "sheet" | "file" = "sheet"): string {
  const sum = (key: keyof Pick<ImportTabSummary, "add" | "update" | "errors">) => result.tabs.reduce((n, t) => n + t[key], 0);
  const add = sum("add");
  const update = sum("update");
  const errors = sum("errors");
  const work = [add && `${add} to add`, update && `${update} to update`].filter(Boolean).join(", ");
  if (result.applied) {
    const done = [add && `${add} added`, update && `${update} updated`].filter(Boolean).join(", ");
    return `Imported: ${done || "nothing new"}.`;
  }
  if (errors) {
    const where = source === "sheet" ? "They're marked in the sheet and listed below. Fix them, then preview again." : "They're listed below. Fix them in the file, then drop it again.";
    return `${errors} ${errors === 1 ? "row has an error" : "rows have errors"}. ${where}`;
  }
  if (result.ready) return `Preview ready: ${work}. Check it below, then import.`;
  return "Nothing new to import: every row is already in Kerdos.";
}
