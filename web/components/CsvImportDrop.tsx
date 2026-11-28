"use client";

import { useRouter } from "next/navigation";
import { useRef, useState, useTransition, type DragEvent } from "react";
import { applyCsv, previewCsv } from "@/app/(app)/actions";
import { ImportSummary } from "@/components/ImportSummary";
import { Button } from "@/components/ui/Button";
import type { ImportResult } from "@/lib/api/types";
import { cn } from "@/lib/utils";

const MAX_BYTES = 700 * 1024; // the backend takes up to 700 KB
const MAX_ERRORS = 8;

type State =
  | { step: "idle" }
  | { step: "preview"; name: string; content: string; result: ImportResult; notice: string }
  | { step: "done"; notice: string }
  | { step: "failed"; error: string };

const TEMPLATES = [
  { kind: "clients", label: "clients" },
  { kind: "payments", label: "payments" },
  { kind: "cashflows", label: "cash flows" },
];

// Drop a CSV of clients and suppliers, payments or cash flows (or choose one): Kerdos shows what
// importing it would do, and imports it on one more click. Nothing changes before that click.
export function CsvImportDrop({ className }: { className?: string }) {
  const router = useRouter();
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const [state, setState] = useState<State>({ step: "idle" });
  const [busy, start] = useTransition();

  function read(file: File | undefined) {
    if (!file) return;
    if (!/\.(csv|txt)$/i.test(file.name) && !file.type.includes("csv")) {
      setState({ step: "failed", error: `${file.name} isn't a CSV file. Save it as CSV (UTF-8) and drop it again.` });
      return;
    }
    if (file.size > MAX_BYTES) {
      setState({ step: "failed", error: `${file.name} is too big: import at most a few thousand rows at a time.` });
      return;
    }
    start(async () => {
      const content = await file.text();
      const out = await previewCsv(content);
      if (!out.ok) {
        if (out.signedOut) router.push("/login");
        setState({ step: "failed", error: out.error });
        return;
      }
      setState({ step: "preview", name: file.name, content, result: out.result, notice: out.notice });
    });
  }

  function apply() {
    if (state.step !== "preview" || !state.result.preview_token) return;
    const { content, result } = state;
    start(async () => {
      const out = await applyCsv(content, result.preview_token!);
      if (!out.ok) {
        if (out.signedOut) router.push("/login");
        setState({ step: "failed", error: `${out.error} Drop the file again to see a new preview.` });
        return;
      }
      setState({ step: "done", notice: out.notice });
      router.refresh();
    });
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    setOver(false);
    read(e.dataTransfer.files?.[0]);
  }

  const errors =
    state.step === "preview"
      ? state.result.rows.filter((r) => r.action === "error").map((r) => ({ tab: r.tab, row: r.row, message: r.message ?? "" }))
      : [];
  const hasErrors = errors.length > 0;

  return (
    <div className={cn("grid grid-cols-[minmax(0,1fr)] gap-3", className)}>
      <div
        role="group"
        aria-label="Import from a CSV file"
        onDragOver={(e) => {
          e.preventDefault();
          e.dataTransfer.dropEffect = "copy";
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={onDrop}
        className={cn(
          "flex flex-wrap items-center justify-between gap-3 rounded-lg border-2 border-dashed px-4 py-3 text-sm transition-colors",
          over ? "border-accent bg-accent/10" : "border-border",
          busy && "opacity-70",
        )}
      >
        <p className="text-muted">
          {busy ? "Checking the file…" : "Drop a CSV of clients and suppliers, payments or cash flows here to import it."}
          <span className="block text-xs">
            Templates:{" "}
            {TEMPLATES.map((t, i) => (
              <span key={t.kind}>
                {i ? " · " : null}
                <a className="underline underline-offset-2 hover:text-foreground" href={`/export/import-template?kind=${t.kind}`}>
                  {t.label}
                </a>
              </span>
            ))}
          </span>
        </p>
        <input
          ref={input}
          type="file"
          accept=".csv,text/csv"
          className="sr-only"
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => {
            read(e.target.files?.[0]);
            e.target.value = "";
          }}
        />
        <Button size="sm" disabled={busy} onClick={() => input.current?.click()}>
          Choose file
        </Button>
      </div>

      {state.step === "failed" ? (
        <p role="alert" className="rounded-md border border-danger/40 bg-danger/10 px-4 py-3 text-sm text-danger">
          {state.error}
        </p>
      ) : null}
      {state.step === "done" ? (
        <p role="status" className="rounded-md border border-accent/40 bg-accent/10 px-4 py-3 text-sm text-accent">
          {state.notice}
        </p>
      ) : null}
      {state.step === "preview" ? (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
          <p
            role={hasErrors ? "alert" : "status"}
            className={cn(
              "rounded-md border px-4 py-3 text-sm",
              hasErrors ? "border-danger/40 bg-danger/10 text-danger" : "border-accent/40 bg-accent/10 text-accent",
            )}
          >
            <span className="font-medium">{state.name}:</span> {state.notice}
          </p>
          <ImportSummary tabs={state.result.tabs} errors={errors.slice(0, MAX_ERRORS)} moreErrors={Math.max(0, errors.length - MAX_ERRORS)} />
          <div className="flex flex-wrap gap-3">
            {state.result.ready ? (
              <Button variant="primary" disabled={busy} onClick={apply}>
                {busy ? "Importing…" : "Import"}
              </Button>
            ) : null}
            <Button disabled={busy} onClick={() => setState({ step: "idle" })}>
              {state.result.ready ? "Cancel" : "Close"}
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  );
}
