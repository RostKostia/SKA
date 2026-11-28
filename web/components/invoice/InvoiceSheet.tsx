import type { FormParty, InvoiceForm } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";
import { cn } from "@/lib/utils";

// The invoice form, laid out like the PDF: a white "paper" sheet in light and dark theme alike.
export function InvoiceSheet({ form, className }: { form: InvoiceForm; className?: string }) {
  const money = (c: number) => formatMoney(c, form.Currency || "EUR");
  const vatRows = form.VATRows ?? [];
  return (
    <article
      aria-label={`Invoice ${form.Number}`}
      className={cn("mx-auto w-full max-w-[820px] rounded-md bg-white p-8 text-[#111] shadow-lg ring-1 ring-black/10 sm:p-12", className)}
    >
      <header className="flex flex-wrap items-start justify-between gap-6">
        <div>
          <h2 className="text-4xl font-extrabold tracking-tight">INVOICE</h2>
          {form.Status ? <p className="mt-2 text-sm font-bold uppercase tracking-wide text-[#6b6b6b]">{form.Status}</p> : null}
        </div>
        <dl className="grid min-w-64 grid-cols-[auto_1fr] gap-x-8 gap-y-1.5 text-sm">
          <dt className="font-bold">Invoice Number</dt>
          <dd className="text-right tabular-nums">{form.Number}</dd>
          <dt className="font-bold">Invoice Date</dt>
          <dd className="text-right">{form.IssueDate}</dd>
          <dt className="font-bold">Due Date</dt>
          <dd className="text-right">{form.DueDate}</dd>
        </dl>
      </header>
      <hr className="my-6 h-[3px] border-0 bg-[#ccc]" />

      <section className="grid gap-8 sm:grid-cols-2">
        <PartyBlock title="From" party={form.Seller} />
        <PartyBlock title="Bill To" party={form.Buyer} />
      </section>
      <hr className="my-6 border-0 border-t border-dotted border-[#bbb]" />

      <h3 className="mb-3 text-lg font-bold">Products</h3>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[520px] border-collapse text-sm">
          <thead>
            <tr className="bg-[#4a4a4a] text-left text-white">
              <th className="px-3 py-2.5 font-bold">Description</th>
              <th className="px-3 py-2.5 text-right font-bold">Quantity</th>
              <th className="px-3 py-2.5 text-right font-bold">Unit Price</th>
              <th className="px-3 py-2.5 text-right font-bold">VAT</th>
              <th className="px-3 py-2.5 text-right font-bold">Amount</th>
            </tr>
          </thead>
          <tbody>
            {form.Lines.map((l, i) => (
              <tr key={i} className="border-b border-[#ccc] align-top">
                <td className="px-3 py-3">
                  <span className="block font-bold">{l.Description}</span>
                  {l.Detail ? <span className="block text-xs text-[#6b6b6b]">{l.Detail}</span> : null}
                </td>
                <td className="px-3 py-3 text-right tabular-nums">{l.Quantity}</td>
                <td className="px-3 py-3 text-right tabular-nums">{money(l.UnitPriceCents)}</td>
                <td className="px-3 py-3 text-right">{l.VATLabel}</td>
                <td className="px-3 py-3 text-right tabular-nums">{money(l.NetCents)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <dl className="ml-auto mt-6 grid max-w-sm grid-cols-[1fr_auto] gap-y-1.5 [&>dd]:pl-6 text-sm">
        <dt>Subtotal (net)</dt>
        <dd className="text-right tabular-nums">{money(form.NetCents)}</dd>
        {vatRows.map((r) => (
          <div key={r.Label} className="contents">
            <dt>{r.Label.endsWith("%") ? `VAT ${r.Label}` : r.Label} on {money(r.BaseCents)}</dt>
            <dd className="text-right tabular-nums">{money(r.VATCents)}</dd>
          </div>
        ))}
        <dt className="mt-2 border-t border-[#ccc] pt-4 text-base">Total</dt>
        <dd className="mt-2 border-t border-[#ccc] pt-3 text-right text-3xl font-extrabold tabular-nums">{money(form.TotalCents)}</dd>
        {form.PaidCents > 0 ? (
          <>
            <dt>Paid</dt>
            <dd className="text-right tabular-nums">-{money(form.PaidCents)}</dd>
            <dt className="font-bold">Amount due</dt>
            <dd className="text-right font-bold tabular-nums">{money(form.TotalCents - form.PaidCents)}</dd>
          </>
        ) : null}
      </dl>

      <section className="mt-10 grid gap-2 sm:grid-cols-[10rem_1fr]">
        <h3 className="font-bold">Additional Notes</h3>
        <ul className="grid gap-1 text-sm">
          {form.IBAN ? <li>Pay by bank transfer to IBAN {form.IBAN}, quoting {form.Number}.</li> : null}
          {form.PayURL ? (
            <li>
              Pay online:{" "}
              <a className="underline" href={form.PayURL}>
                {form.PayURL}
              </a>
            </li>
          ) : null}
          {form.Reference ? <li>Jinius e-invoice: {form.Reference}</li> : null}
          {(form.Notes ?? []).map((n) => (
            <li key={n}>{n}</li>
          ))}
          {!form.IBAN && !form.PayURL && !form.Reference && !(form.Notes ?? []).length ? <li>No additional notes</li> : null}
        </ul>
      </section>

      {form.Terms?.length ? (
        <footer className="mt-12 border-t-2 border-[#ccc] pt-3 text-[0.7rem] leading-relaxed">
          <p className="font-bold">TERMS AND CONDITIONS</p>
          <ol className="list-inside list-decimal">
            {form.Terms.map((t) => (
              <li key={t}>{t}</li>
            ))}
          </ol>
        </footer>
      ) : null}
    </article>
  );
}

function PartyBlock({ title, party }: { title: string; party: FormParty }) {
  const ids = [party.VAT && `VAT No. ${party.VAT}`, party.TIC && `TIC ${party.TIC}`, party.RegNo && `Reg. No. ${party.RegNo}`].filter(Boolean);
  return (
    <div className="grid content-start gap-3 text-sm">
      <h3 className="text-lg font-bold">{title}</h3>
      <Field label="Company">{party.Name}</Field>
      {party.Address?.length ? <Field label="Address">{party.Address.map((a) => <span key={a} className="block">{a}</span>)}</Field> : null}
      {ids.length ? <Field label="Tax Details">{ids.map((s) => <span key={s as string} className="block">{s}</span>)}</Field> : null}
      {party.Email ? <Field label="Email">{party.Email}</Field> : null}
    </div>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <p className="text-xs font-bold">{label}</p>
      <div>{children}</div>
    </div>
  );
}
