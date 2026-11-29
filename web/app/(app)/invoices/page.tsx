import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";
import {
  acceptPayment,
  applyReminders,
  cancelInvoice,
  declinePayment,
  goLive,
  importFromJinius,
  openCampaign,
  sendAllToJinius,
  syncJinius,
} from "@/app/(app)/actions";
import { CopyLinkButton } from "@/components/invoice/CopyLinkButton";
import { JiniusBadge } from "@/components/invoice/JiniusBadge";
import { CampaignChat } from "@/components/chat/CampaignChat";
import { CsvImportDrop } from "@/components/CsvImportDrop";
import { apiErrorView } from "@/components/ErrorPanel";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { ReminderEditor } from "@/components/reminders/ReminderEditor";
import { ReminderFields } from "@/components/reminders/ReminderFields";
import { Badge, StatusBadge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Table, TBody, Td, Th, THead, Tr } from "@/components/ui/Table";
import { getApi } from "@/lib/api";
import type { Direction, DisplayStatus, Invoice, PaymentDeclaration, PaymentSuggestion, ReminderRow } from "@/lib/api/types";
import { formatDate, formatMoney } from "@/lib/format";
import { fold } from "@/lib/search";
import { statusMeta } from "@/lib/status";
import { cn } from "@/lib/utils";

export const metadata: Metadata = { title: "Invoices · Kerdos" };

// Behind the session-reading shell, so this page blocks on the server instead of prerendering instantly.
export const instant = false;

type Params = Record<string, string | string[] | undefined>;

const STATUSES: DisplayStatus[] = ["unpaid", "overdue", "partially_paid", "paid", "financed", "draft", "cancelled"];
const SORTS: Record<string, { label: string; key: (i: Invoice) => string | number }> = {
  due_date: { label: "Due date", key: (i) => i.due_date },
  issue_date: { label: "Issue date", key: (i) => i.issue_date },
  amount: { label: "Amount", key: (i) => i.amount_cents },
  number: { label: "Number", key: (i) => i.number },
  counterparty: { label: "Client or supplier", key: (i) => i.counterparty_name },
};
const TABS: { direction: Direction; label: string }[] = [
  { direction: "receivable", label: "Receivable" },
  { direction: "payable", label: "Payable" },
];
const OPEN: DisplayStatus[] = ["unpaid", "overdue", "partially_paid"];

const one = (value: string | string[] | undefined) => (Array.isArray(value) ? value[0] : value) ?? "";

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="grid min-w-36 gap-1 text-sm font-medium">
      {label}
      {children}
    </label>
  );
}

async function InvoicesPageContent({ searchParams }: { searchParams: Promise<Params> }) {
  const params = await searchParams;
  const direction: Direction = one(params.direction) === "payable" ? "payable" : "receivable";
  const status = STATUSES.find((s) => s === one(params.status));
  const sort = SORTS[one(params.sort)] ? one(params.sort) : "due_date";
  const desc = one(params.order) === "desc";
  const needle = fold(one(params.q).trim());

  let invoices: Invoice[];
  let owner = false;
  let live = true;
  let declarations: PaymentDeclaration[] = [];
  let suggestions: PaymentSuggestion[] = [];
  let schedule: ReminderRow[] = [];
  try {
    const api = getApi();
    const receivable = direction === "receivable";
    let me;
    [invoices, me, declarations, suggestions, schedule] = await Promise.all([
      api.listInvoices({ direction, status }),
      api.getMe().catch(() => null),
      receivable ? api.listPaymentDeclarations() : Promise.resolve([]),
      receivable ? api.listPaymentSuggestions() : Promise.resolve([]),
      receivable ? api.getReminderSchedule() : Promise.resolve([]),
    ]);
    owner = me?.role === "admin"; // Google Sheets import is for the owner only
    live = (await api.getDashboard().catch(() => null))?.live ?? true;
  } catch (error) {
    return apiErrorView(error);
  }
  // A declaration is a client's word; a bank match is a hint. Neither pays the invoice.
  const declared = new Map(declarations.map((d) => [d.invoice_id, d]));
  const bankMatch = new Set(suggestions.map((s) => s.invoice_id));
  const reminders = new Map(schedule.map((r) => [r.invoice_id, r]));
  const showReminders = direction === "receivable";
  const key = SORTS[sort].key;
  const shown = invoices
    .filter((i) => !needle || fold(`${i.counterparty_name} ${i.number} ${i.description}`).includes(needle))
    .sort((a, b) => {
      const [x, y] = [key(a), key(b)];
      return (x < y ? -1 : x > y ? 1 : 0) * (desc ? -1 : 1);
    });

  const keep = new URLSearchParams();
  for (const name of ["q", "status", "sort", "order"]) if (one(params[name])) keep.set(name, one(params[name]));
  const here = (dir: Direction) => `/invoices?${new URLSearchParams({ direction: dir, ...Object.fromEntries(keep) })}`;
  const returnTo = here(direction);
  // The side panel shows one campaign's chat while ?chat= names it.
  const chatId = /^[0-9a-f-]{36}$/i.test(one(params.chat)) ? one(params.chat) : "";

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title="Invoices"
        actions={
          <div className="flex flex-wrap gap-3">
            <Button asChild variant="primary">
              <Link href="/invoices/new">New invoice</Link>
            </Button>
            <form action={sendAllToJinius}>
              <input type="hidden" name="returnTo" value={returnTo} />
              <Button type="submit" title="Issue on Jinius every open invoice that isn't there yet (clients need two of VAT number, TIC and registration number). No second email goes out.">
                Send all to Jinius
              </Button>
            </form>
            <form action={importFromJinius}>
              <input type="hidden" name="returnTo" value={returnTo} />
              <Button type="submit" title="Bring the invoices that are on Jinius into Kerdos: ones you issued and ones you received. Nothing is sent.">
                Import from Jinius
              </Button>
            </form>
            <form action={syncJinius}>
              <input type="hidden" name="returnTo" value={returnTo} />
              <Button type="submit" title="Send invoices that weren't sent yet and bring back their Jinius status. Runs by itself every 15 minutes.">
                Sync with Jinius
              </Button>
            </form>
            {owner ? (
              <Button asChild>
                <Link href="/account#google-sheets">Import from Google Sheets</Link>
              </Button>
            ) : null}
            <Button asChild>
              <a href={`/export/invoices?format=csv&direction=${direction}`}>Export CSV</a>
            </Button>
          </div>
        }
      />

      {owner && !live ? (
        <details className="reveal rounded-lg border border-danger/40 bg-danger/5 p-4 text-sm">
          <summary className="cursor-pointer font-medium">Go live: remove the sample invoices</summary>
          <form action={goLive} className="mt-3 grid gap-3">
            <input type="hidden" name="returnTo" value={returnTo} />
            <p className="text-muted">
              Deletes the demo&apos;s sample invoices (the mock ones and the sample bills) with their payments, emails and reminders. Your
              real invoices and the sample balance stay. From then on the mock can&apos;t create invoices, the demo reset and skip-time are off,
              and invoices need Jinius connected. This can&apos;t be undone.
            </p>
            <label className="flex items-center gap-2">
              <input type="checkbox" name="confirm" value="yes" required className="size-4 accent-[var(--accent)]" />
              I understand: delete the sample invoices and go live.
            </label>
            <div>
              <Button type="submit" variant="danger">Remove sample invoices and go live</Button>
            </div>
          </form>
        </details>
      ) : null}

      {owner ? <CsvImportDrop className="reveal" /> : null}

      <nav aria-label="Direction" className="reveal inline-flex w-fit gap-1 rounded-lg border border-border bg-surface p-1" style={{ "--i": 1 } as React.CSSProperties}>
        {TABS.map((tab) => {
          const current = tab.direction === direction;
          return (
            <Link
              key={tab.direction}
              href={here(tab.direction)}
              aria-current={current ? "page" : undefined}
              className={cn(
                "rounded-md px-3 py-1.5 text-sm font-medium text-muted transition-colors hover:text-foreground",
                current && "bg-surface-raised text-foreground",
              )}
            >
              {tab.label}
            </Link>
          );
        })}
      </nav>

      <form className="reveal flex flex-wrap items-end gap-3" role="search" action="/invoices" style={{ "--i": 2 } as React.CSSProperties}>
        <input type="hidden" name="direction" value={direction} />
        <div className="min-w-60 flex-1">
          <label className="sr-only" htmlFor="invoice-search">Search invoices</label>
          <Input id="invoice-search" name="q" defaultValue={one(params.q)} placeholder="Search by name, number or description" />
        </div>
        <Field label="Status">
          <Select name="status" defaultValue={status ?? ""}>
            <option value="">All</option>
            {STATUSES.map((s) => (
              <option key={s} value={s}>{statusMeta(s).label}</option>
            ))}
          </Select>
        </Field>
        <Field label="Sort by">
          <Select name="sort" defaultValue={sort}>
            {Object.entries(SORTS).map(([value, s]) => (
              <option key={value} value={value}>{s.label}</option>
            ))}
          </Select>
        </Field>
        <Field label="Order">
          <Select name="order" defaultValue={desc ? "desc" : "asc"}>
            <option value="asc">Ascending</option>
            <option value="desc">Descending</option>
          </Select>
        </Field>
        <Button type="submit" variant="primary">Apply</Button>
      </form>

      {shown.length === 0 ? (
        <Card>
          <p className="text-muted">No invoices match. Clear the search or the status filter.</p>
        </Card>
      ) : (
        <div className="reveal" style={{ "--i": 3 } as React.CSSProperties}>
          <Table caption={direction === "receivable" ? "Receivable invoices" : "Payable invoices"}>
            <THead>
              <Tr>
                {showReminders ? <Th><span className="sr-only">Select</span></Th> : null}
                <Th>Number</Th>
                <Th>{direction === "receivable" ? "Client" : "Supplier"}</Th>
                <Th className="text-right">Amount</Th>
                <Th>Issued</Th>
                <Th>Due</Th>
                <Th>Status</Th>
                {showReminders ? (
                  <>
                    <Th>Reminder text</Th>
                    <Th>Frequency</Th>
                    <Th>Next reminder</Th>
                  </>
                ) : null}
                <Th><span className="sr-only">Actions</span></Th>
              </Tr>
            </THead>
            <TBody>
              {shown.map((i) => (
                <Tr key={i.id}>
                  {showReminders ? (
                    <Td>
                      {reminders.has(i.id) ? (
                        <input type="checkbox" name="ids" value={i.id} form="bulk-reminders" aria-label={`Select ${i.number}`} className="size-4 accent-[var(--accent)]" />
                      ) : null}
                    </Td>
                  ) : null}
                  <Th scope="row" className="whitespace-nowrap text-left font-medium normal-case tracking-normal text-foreground">
                    <Link
                      href={i.direction === "receivable" ? `/invoices/${i.id}` : `/invoices/${i.id}/pay`}
                      className="underline-offset-4 hover:underline"
                      title="Open the invoice form"
                    >
                      {i.number}
                    </Link>
                  </Th>
                  <Td>
                    <span className="block max-w-56 truncate" title={i.counterparty_name}>{i.counterparty_name}</span>
                  </Td>
                  <Td className="whitespace-nowrap text-right">{formatMoney(i.amount_cents, i.currency)}</Td>
                  <Td className="whitespace-nowrap">{formatDate(i.issue_date)}</Td>
                  <Td className="whitespace-nowrap">{formatDate(i.due_date)}</Td>
                  <Td>
                    <div className="flex flex-wrap gap-1">
                      <StatusBadge status={i.display_status} compact />
                      <JiniusBadge invoice={i} />
                      {declared.has(i.id) ? (
                        <Badge tone="warning" title="The client says they paid. The invoice stays unpaid until you confirm it.">
                          Payment declared
                        </Badge>
                      ) : null}
                      {bankMatch.has(i.id) ? (
                        <Badge tone="info" title="A bank payment may match this invoice. It becomes paid only when the client pays through Jinius or confirms their payment.">
                          Bank match
                        </Badge>
                      ) : null}
                    </div>
                  </Td>
                  {showReminders ? (
                    <>
                      <Td>{reminders.has(i.id) ? <Badge tone={reminders.get(i.id)!.custom_text ? "info" : "neutral"}>{reminders.get(i.id)!.custom_text ? "Custom" : "Standard"}</Badge> : null}</Td>
                      <Td>
                        {reminders.has(i.id) ? (
                          <span className="grid max-w-60 gap-0.5 text-sm">
                            <span>{reminders.get(i.id)!.summary}</span>
                            <span className="text-xs text-muted">
                              {{ invoice: "Set for this invoice", you: "From your settings", company: "Company default" }[reminders.get(i.id)!.source]}
                            </span>
                          </span>
                        ) : null}
                      </Td>
                      <Td className="whitespace-nowrap text-sm">
                        {reminders.has(i.id)
                          ? reminders.get(i.id)!.next_date
                            ? formatDate(reminders.get(i.id)!.next_date!)
                            : <span className="text-muted">{reminders.get(i.id)!.stopped}</span>
                          : null}
                      </Td>
                    </>
                  ) : null}
                  <Td className="whitespace-nowrap text-right">
                    <div className="flex justify-end gap-2">
                      {reminders.has(i.id) ? <ReminderEditor row={reminders.get(i.id)!} number={i.number} returnTo={returnTo} /> : null}
                      {declared.has(i.id) ? (
                        <>
                          <form action={acceptPayment}>
                            <input type="hidden" name="id" value={declared.get(i.id)!.id} />
                            <input type="hidden" name="returnTo" value={returnTo} />
                            <Button type="submit" size="sm" variant="primary">Confirm payment</Button>
                          </form>
                          <form action={declinePayment}>
                            <input type="hidden" name="id" value={declared.get(i.id)!.id} />
                            <input type="hidden" name="returnTo" value={returnTo} />
                            <Button type="submit" size="sm">Decline</Button>
                          </form>
                        </>
                      ) : null}
                      {/* A supplier's bill: Pay opens the "Pay this invoice" window. Our own invoice: copy the client's pay link. */}
                      {OPEN.includes(i.display_status) && i.direction === "payable" ? (
                        <Button asChild size="sm" variant="primary">
                          <Link href={`/invoices/${i.id}/pay`}>Pay</Link>
                        </Button>
                      ) : null}
                      {OPEN.includes(i.display_status) && i.direction === "receivable" ? (
                        <CopyLinkButton link={i.payment_link_url ?? (i.pay_token ? `/pay/${i.pay_token}` : `/invoices/${i.id}/pay`)} />
                      ) : null}
                      {i.direction === "receivable" ? (
                        <Button asChild size="sm">
                          <a href={`/export/invoice-pdf/${i.id}`} target="_blank" rel="noopener" title="The invoice as PDF, as attached to its emails">
                            PDF
                          </a>
                        </Button>
                      ) : null}
                      {i.direction === "receivable" && OPEN.includes(i.display_status) ? (
                        <form action={openCampaign}>
                          <input type="hidden" name="id" value={i.id} />
                          <input type="hidden" name="returnTo" value={returnTo} />
                          <Button type="submit" size="sm">Remind</Button>
                        </form>
                      ) : null}
                      {i.status === "sent" && !i.is_financed && i.outstanding_cents > 0 ? (
                        <form action={cancelInvoice}>
                          <input type="hidden" name="id" value={i.id} />
                          <input type="hidden" name="returnTo" value={returnTo} />
                          <Button type="submit" size="sm">Cancel</Button>
                        </form>
                      ) : null}
                    </div>
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        </div>
      )}

      {showReminders && schedule.length > 0 ? (
        <form id="bulk-reminders" action={applyReminders} className="reveal grid gap-4 rounded-lg border border-border bg-surface p-5" style={{ "--i": 4 } as React.CSSProperties}>
          <div className="grid gap-1">
            <h2 className="text-base font-semibold">Apply to selected rows</h2>
            <p className="text-sm text-muted">Tick invoices in the table, set what should change and leave the rest blank to keep following your settings.</p>
          </div>
          <input type="hidden" name="returnTo" value={returnTo} />
          <ReminderFields />
          <div>
            <Button type="submit">Apply to selected rows</Button>
          </div>
        </form>
      ) : null}

      {chatId ? (
        <>
          <Link href={returnTo} aria-label="Close the chat" className="fixed inset-0 z-40 bg-black/50" />
          <aside aria-label="Reminder chat" className="fixed inset-y-0 right-0 z-50 flex w-[min(34rem,100vw)] flex-col border-l border-border bg-surface shadow-xl">
            <header className="flex items-center justify-between gap-3 border-b border-border px-5 py-4">
              <h2 className="text-base font-semibold">Reminder chat</h2>
              <Button asChild size="sm">
                <Link href={returnTo}>Close</Link>
              </Button>
            </header>
            <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
              <Suspense fallback={<PageFallback />}>
                <CampaignChat campaignId={chatId} returnTo={`${returnTo}&chat=${encodeURIComponent(chatId)}`} />
              </Suspense>
            </div>
          </aside>
        </>
      ) : null}
    </div>
  );
}

export default function InvoicesPage(props: { searchParams: Promise<Params> }) {
  return (
    <Suspense fallback={<PageFallback />}>
      <InvoicesPageContent {...props} />
    </Suspense>
  );
}
