"use client";

import { useState } from "react";
import { createInvoice, findEmailOnJinius } from "@/app/(app)/actions";
import { Button } from "@/components/ui/Button";
import type { Counterparty, NewInvoiceLine, TaxCode } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";
import { lineNet, lineVat, TAX_CODES, taxInfo, toCents, toMilli, vatTotals } from "@/lib/vat";

type Row = { description: string; quantity: string; unit: NewInvoiceLine["unit"]; price: string; code: TaxCode };

const blank = (code: TaxCode): Row => ({ description: "", quantity: "1", unit: "service", price: "", code });
const cell = "w-full rounded border border-[#ccc] bg-white px-2 py-1.5 text-sm text-[#111] focus-visible:border-[#4a4a4a] focus-visible:outline-none";

// The invoice form to fill in: the same layout as the printed invoice, with VAT worked out per
// line as you type (the server computes it again the same way). Submitting issues it on Jinius
// and emails it with the PDF.
export function InvoiceComposer({ clients, defaultCode = "NineteenPercent" }: { clients: Counterparty[]; defaultCode?: TaxCode }) {
  const [clientName, setClientName] = useState(clients[0]?.name ?? "");
  const [lookup, setLookup] = useState<{ busy: boolean; note: string }>({ busy: false, note: "" });
  const [rows, setRows] = useState<Row[]>([blank(defaultCode)]);
  const [reason, setReason] = useState("");
  const [emails, setEmails] = useState<Record<string, string>>({});
  const parsed = rows.map((r) => ({ quantityMilli: toMilli(r.quantity), unitPriceCents: toCents(r.price), code: r.code }));
  const totals = vatTotals(parsed);
  const needsReason = rows.some((r) => taxInfo(r.code).exempt);
  const lines: NewInvoiceLine[] = rows
    .filter((r) => r.description.trim())
    .map((r) => ({ description: r.description.trim(), quantity_milli: toMilli(r.quantity), unit: r.unit, unit_price_cents: toCents(r.price), tax_code: r.code }));
  const client = clients.find((c) => c.name.trim().toLowerCase() === clientName.trim().toLowerCase());
  const clientId = client?.id ?? "";
  const key = clientName.trim().toLowerCase();
  const email = emails[key] ?? client?.email ?? "";
  const emailOk = /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim());
  const valid = clientName.trim() && emailOk && lines.length === rows.length && lines.every((l) => l.quantity_milli > 0 && l.unit_price_cents > 0);
  const set = (i: number, patch: Partial<Row>) => setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const eur = (c: number) => formatMoney(c, "EUR");

  return (
    <form action={createInvoice} className="mx-auto grid w-full max-w-[820px] gap-0 rounded-md bg-white p-8 text-[#111] shadow-lg ring-1 ring-black/10 sm:p-12">
      <input type="hidden" name="returnTo" value="/invoices/new" />
      <input type="hidden" name="lines" value={JSON.stringify(lines)} />
      <header className="flex flex-wrap items-start justify-between gap-6">
        <h2 className="text-4xl font-extrabold tracking-tight">INVOICE</h2>
        <dl className="grid min-w-64 grid-cols-[auto_1fr] gap-x-8 gap-y-1.5 text-sm">
          <dt className="font-bold">Invoice Number</dt>
          <dd className="text-right text-[#6b6b6b]">next serial, e.g. KRD-{new Date().getFullYear()}-0001</dd>
          <dt className="font-bold">Invoice Date</dt>
          <dd className="text-right">today</dd>
          <dt className="font-bold">Due Date</dt>
          <dd className="grid justify-items-end gap-1">
            <input type="date" name="due_date" aria-label="Due date" className={`${cell} w-auto text-right`} />
            <span className="text-xs text-[#6b6b6b]">Empty: your payment terms</span>
          </dd>
        </dl>
      </header>
      <hr className="my-6 h-[3px] border-0 bg-[#ccc]" />

      <section className="grid gap-2 text-sm sm:max-w-sm">
        <h3 className="text-lg font-bold">Bill To</h3>
        <label className="grid gap-1">
          <span className="text-xs font-bold">Company</span>
          <input
            list="kerdos-clients"
            className={cell}
            value={clientName}
            onChange={(e) => {
              setClientName(e.target.value);
              setLookup({ busy: false, note: "" });
            }}
            placeholder="Pick a client or type a new name"
            required
          />
          <datalist id="kerdos-clients">
            {clients.map((c) => (
              <option key={c.id} value={c.name} />
            ))}
          </datalist>
        </label>
        {clientId ? <input type="hidden" name="counterparty_id" value={clientId} /> : <input type="hidden" name="counterparty_name" value={clientName.trim()} />}
        <p className="text-xs text-[#6b6b6b]">{!clientName.trim() ? "" : client ? "Existing client." : "New client: saved when you send."}</p>
        <label className="grid gap-1">
          <span className="text-xs font-bold">Email</span>
          <div className="flex gap-2">
            <input
              name="email"
              type="email"
              required
              className={cell}
              value={email}
              onChange={(e) => setEmails((m) => ({ ...m, [key]: e.target.value }))}
              placeholder="client@example.com"
              autoComplete="email"
            />
            {clientId ? (
              <button
                type="button"
                disabled={lookup.busy}
                className="shrink-0 rounded border border-[#ccc] px-3 text-sm hover:bg-[#f3f3f3] disabled:opacity-60"
                title="Jinius invoices carry no email; Kerdos looks in the payments you sent this company through Jinius."
                onClick={async () => {
                  setLookup({ busy: true, note: "" });
                  try {
                    const r = await findEmailOnJinius(clientId);
                    if (r.email) setEmails((m) => ({ ...m, [key]: r.email }));
                    setLookup({ busy: false, note: r.note });
                  } catch {
                    setLookup({ busy: false, note: "Could not reach the server." });
                  }
                }}
              >
                {lookup.busy ? "Looking…" : "Find on Jinius"}
              </button>
            ) : null}
          </div>
        </label>
        <p className="text-xs text-[#6b6b6b]">
          {lookup.note
            ? lookup.note
            : !email
              ? "Add the address the invoice goes to."
              : !emailOk
                ? "That doesn't look like an email address."
                : client && email.trim() !== client.email
                  ? `Saved for ${client.name} when you send.`
                  : "The invoice and reminders go here."}
        </p>
      </section>
      <hr className="my-6 border-0 border-t border-dotted border-[#bbb]" />

      <h3 className="mb-3 text-lg font-bold">Products</h3>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[640px] border-collapse text-sm">
          <thead>
            <tr className="bg-[#4a4a4a] text-left text-white">
              <th className="px-2 py-2.5 font-bold">Description</th>
              <th className="w-20 px-2 py-2.5 text-right font-bold">Qty</th>
              <th className="w-28 px-2 py-2.5 font-bold">Unit</th>
              <th className="w-28 px-2 py-2.5 text-right font-bold">Unit Price €</th>
              <th className="w-32 px-2 py-2.5 font-bold">VAT</th>
              <th className="w-24 px-2 py-2.5 text-right font-bold">Amount</th>
              <th className="w-8" />
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => {
              const net = lineNet(toMilli(r.quantity), toCents(r.price));
              return (
                <tr key={i} className="border-b border-[#ccc] align-top">
                  <td className="px-2 py-2">
                    <input aria-label={`Line ${i + 1} description`} className={cell} value={r.description} onChange={(e) => set(i, { description: e.target.value })} placeholder="What you did or sold" />
                  </td>
                  <td className="px-2 py-2">
                    <input aria-label={`Line ${i + 1} quantity`} className={`${cell} text-right`} inputMode="decimal" value={r.quantity} onChange={(e) => set(i, { quantity: e.target.value })} />
                  </td>
                  <td className="px-2 py-2">
                    <select aria-label={`Line ${i + 1} unit`} className={cell} value={r.unit} onChange={(e) => set(i, { unit: e.target.value as Row["unit"] })}>
                      <option value="service">service</option>
                      <option value="hour">hour</option>
                      <option value="day">day</option>
                      <option value="item">item</option>
                    </select>
                  </td>
                  <td className="px-2 py-2">
                    <input aria-label={`Line ${i + 1} unit price`} className={`${cell} text-right`} inputMode="decimal" value={r.price} onChange={(e) => set(i, { price: e.target.value })} placeholder="0.00" />
                  </td>
                  <td className="px-2 py-2">
                    <select aria-label={`Line ${i + 1} VAT`} className={cell} value={r.code} onChange={(e) => set(i, { code: e.target.value as TaxCode })}>
                      {TAX_CODES.map((t) => (
                        <option key={t.code} value={t.code}>
                          {t.label}
                        </option>
                      ))}
                    </select>
                    <span className="mt-1 block text-right text-xs text-[#6b6b6b]">{eur(lineVat(net, r.code))} VAT</span>
                  </td>
                  <td className="px-2 py-3 text-right tabular-nums">{eur(net)}</td>
                  <td className="py-2">
                    {rows.length > 1 ? (
                      <button type="button" aria-label={`Remove line ${i + 1}`} className="rounded px-2 py-1 text-[#6b6b6b] hover:bg-[#eee]" onClick={() => setRows((rs) => rs.filter((_, j) => j !== i))}>
                        ×
                      </button>
                    ) : null}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <div className="mt-3">
        <button type="button" className="rounded border border-[#ccc] px-3 py-1.5 text-sm hover:bg-[#f3f3f3]" onClick={() => setRows((rs) => [...rs, blank(rs[rs.length - 1]?.code ?? defaultCode)])}>
          + Add line
        </button>
      </div>

      <dl className="ml-auto mt-6 grid w-full max-w-sm grid-cols-[1fr_auto] gap-y-1.5 [&>dd]:pl-6 text-sm">
        <dt>Subtotal (net)</dt>
        <dd className="text-right tabular-nums">{eur(totals.net)}</dd>
        {totals.rows.map((r) => (
          <div key={r.label} className="contents">
            <dt>{r.label.endsWith("%") ? `VAT ${r.label}` : r.label} on {eur(r.base)}</dt>
            <dd className="text-right tabular-nums">{eur(r.vat)}</dd>
          </div>
        ))}
        <dt className="mt-2 border-t border-[#ccc] pt-4 text-base">Total</dt>
        <dd className="mt-2 border-t border-[#ccc] pt-3 text-right text-3xl font-extrabold tabular-nums">{eur(totals.total)}</dd>
      </dl>

      {needsReason ? (
        <label className="mt-6 grid gap-1 text-sm">
          <span className="font-bold">VAT exemption reason</span>
          <input name="exemption_reason" className={cell} maxLength={250} value={reason} onChange={(e) => setReason(e.target.value)} placeholder="Leave empty for the standard wording, e.g. “Exempt from VAT”" />
        </label>
      ) : null}

      <div className="mt-8 flex flex-wrap items-center justify-end gap-3">
        <span className="text-xs text-[#6b6b6b]">Issued on Jinius and emailed with the PDF at once.</span>
        <Button type="submit" variant="primary" disabled={!valid}>
          Create and send
        </Button>
      </div>
    </form>
  );
}
