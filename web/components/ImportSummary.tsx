import { Table, TBody, Td, Th, THead, Tr } from "@/components/ui/Table";
import type { ImportTabSummary } from "@/lib/api/types";

export type ImportError = { tab: string; row: number; message: string };

// What an import preview found, per tab, and the first rows with errors. Shared by the Google
// Sheets import and the CSV drop zone.
export function ImportSummary({ tabs, errors, moreErrors = 0 }: { tabs: ImportTabSummary[]; errors: ImportError[]; moreErrors?: number }) {
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <Table caption="Import preview">
        <THead>
          <Tr>
            <Th>Tab</Th>
            <Th className="text-right">Add</Th>
            <Th className="text-right">Update</Th>
            <Th className="text-right">No change</Th>
            <Th className="text-right">Skipped</Th>
            <Th className="text-right">Errors</Th>
          </Tr>
        </THead>
        <TBody>
          {tabs.map((t) => (
            <Tr key={t.tab}>
              <Td>{t.tab}</Td>
              {t.missing ? (
                <Td colSpan={5} className="text-muted">
                  Tab deleted
                </Td>
              ) : (
                <>
                  <Td className="text-right">{t.add}</Td>
                  <Td className="text-right">{t.update}</Td>
                  <Td className="text-right">{t.unchanged}</Td>
                  <Td className="text-right">{t.skip}</Td>
                  <Td className={t.errors ? "text-right font-semibold text-danger" : "text-right"}>{t.errors}</Td>
                </>
              )}
            </Tr>
          ))}
        </TBody>
      </Table>
      {errors.length ? (
        <ul className="grid gap-1 text-sm text-danger" aria-label="Rows with errors">
          {errors.map((e) => (
            <li key={`${e.tab}-${e.row}`}>
              {e.tab}, row {e.row}: {e.message}
            </li>
          ))}
          {moreErrors ? <li>…and {moreErrors} more.</li> : null}
        </ul>
      ) : null}
    </div>
  );
}
