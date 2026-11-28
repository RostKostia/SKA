import type { CSSProperties } from "react";
import { applyImport, connectDrive, createImportSheet, disconnectDrive, exportSheets, previewImport } from "@/app/(app)/actions";
import { CsvImportDrop } from "@/components/CsvImportDrop";
import { ImportSummary } from "@/components/ImportSummary";
import { ScrollToHash } from "@/components/ScrollToHash";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/Card";
import type { ImportStatus, SheetsStatus } from "@/lib/api/types";
import { formatDate } from "@/lib/format";
import type { StoredPreview } from "@/lib/importPreview";

const day = (iso?: string) => (iso ? formatDate(iso.slice(0, 10)) : "");

function Back() {
  return <input type="hidden" name="returnTo" value="/account" />;
}

function OpenLink({ href, children }: { href: string; children: string }) {
  return (
    <Button asChild>
      <a href={href} target="_blank" rel="noopener noreferrer">
        {children}
      </a>
    </Button>
  );
}

type Props = {
  style?: CSSProperties;
  // null with a problem: the backend couldn't be asked (an older backend without these endpoints, say).
  sheets: SheetsStatus | null;
  imports: ImportStatus | null;
  problem?: string;
  preview: StoredPreview | null;
};

// Export the books to Google Sheets and import clients, suppliers and cash flows (owner only).
export function SheetsCard({ style, sheets, imports, problem, preview }: Props) {
  return (
    <Card id="google-sheets" className="reveal scroll-mt-24" style={style} aria-labelledby="sheets-title">
      <ScrollToHash id="google-sheets" />
      <CardHeader>
        <CardTitle id="sheets-title">Google Sheets</CardTitle>
        {sheets?.connected ? <Badge tone="success">Connected</Badge> : null}
      </CardHeader>
      <CardContent>
        {!sheets || !imports ? (
          <p className="text-sm text-muted">{problem ?? "Google Sheets isn't available right now."}</p>
        ) : !sheets.available ? (
          <p className="text-sm text-muted">{sheets.problem || "Google Sheets isn't set up on this server."}</p>
        ) : !sheets.connected ? (
          <>
            <p className="text-sm text-muted">
              Connect Google Drive to export your books for your accountant, and to import clients, suppliers and cash flows. Kerdos can only
              see the spreadsheets it creates.
            </p>
            <form action={connectDrive}>
              <Button type="submit" variant="primary">
                Connect Google Drive
              </Button>
            </form>
          </>
        ) : (
          <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
            {sheets.google_email ? (
              <p className="text-sm">
                Spreadsheets go to <span className="break-all font-medium">{sheets.google_email}</span>&apos;s Drive.
              </p>
            ) : null}

            <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="sheets-export-title">
              <h3 id="sheets-export-title" className="text-sm font-semibold">
                Export
              </h3>
              <p className="text-sm text-muted">
                Writes sales and purchases with VAT, VAT by quarter, confirmed payments, clients, bank, forecast and cash flows into one spreadsheet. Each
                export rewrites it; tabs you add yourself are kept.
              </p>
              <div className="flex flex-wrap items-center gap-3">
                <form action={exportSheets}>
                  <Back />
                  <Button type="submit" variant="primary">
                    Export to Google Sheets
                  </Button>
                </form>
                {sheets.spreadsheet_url ? <OpenLink href={sheets.spreadsheet_url}>Open spreadsheet</OpenLink> : null}
              </div>
              {sheets.last_exported_at ? <p className="text-xs text-muted">Last exported {day(sheets.last_exported_at)}.</p> : null}
            </section>

            <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="sheets-import-title">
              <h3 id="sheets-import-title" className="text-sm font-semibold">
                Import
              </h3>
              <p className="text-sm text-muted">
                Add clients and suppliers and planned cash flows from a spreadsheet. Payments aren&apos;t imported: an invoice is paid only when the client confirms it. Preview first: nothing changes until you
                import, and nobody gets an email.
              </p>
              <div className="flex flex-wrap items-center gap-3">
                {imports.template_url ? (
                  <>
                    <OpenLink href={imports.template_url}>Open import spreadsheet</OpenLink>
                    <form action={previewImport}>
                      <Back />
                      <Button type="submit" variant={preview?.ready ? "quiet" : "primary"}>
                        {preview ? "Preview again" : "Preview import"}
                      </Button>
                    </form>
                  </>
                ) : (
                  <form action={createImportSheet}>
                    <Back />
                    <Button type="submit" variant="primary">
                      Create import spreadsheet
                    </Button>
                  </form>
                )}
              </div>
              {imports.last_imported_at ? <p className="text-xs text-muted">Last imported {day(imports.last_imported_at)}.</p> : null}

              {preview ? <PreviewResult preview={preview} /> : null}
            </section>

            <form action={disconnectDrive}>
              <Back />
              <Button type="submit" size="sm">
                Disconnect Google Drive
              </Button>
            </form>
          </div>
        )}
        <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="csv-import-title">
          <h3 id="csv-import-title" className="text-sm font-semibold">
            Import from a CSV file
          </h3>
          <CsvImportDrop />
        </section>
      </CardContent>
    </Card>
  );
}

function PreviewResult({ preview }: { preview: StoredPreview }) {
  const missing = preview.tabs.filter((t) => t.missing);
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <ImportSummary tabs={preview.tabs} errors={preview.errors} moreErrors={preview.moreErrors} />

      {missing.length ? (
        <form action={createImportSheet} className="flex flex-wrap items-center gap-3 text-sm text-muted">
          <Back />
          <span>{missing.map((t) => t.tab).join(" and ")} was deleted from the sheet.</span>
          <Button type="submit" size="sm">
            Add it back
          </Button>
        </form>
      ) : null}

      {preview.ready && preview.token ? (
        <form action={applyImport}>
          <Back />
          <input type="hidden" name="previewToken" value={preview.token} />
          <Button type="submit" variant="primary">
            Import
          </Button>
        </form>
      ) : (
        <p className="text-sm text-muted">
          {preview.errors.length ? "Fix the rows marked Error in the sheet, then preview again." : "Nothing to import yet."}
        </p>
      )}
    </div>
  );
}
