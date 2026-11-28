import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";
import { saveCounterpartyTax, syncJinius } from "@/app/(app)/actions";
import { apiErrorView } from "@/components/ErrorPanel";
import { InvoiceSheet } from "@/components/invoice/InvoiceSheet";
import { JiniusBadge } from "@/components/invoice/JiniusBadge";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { getApi } from "@/lib/api";
import type { CounterpartyTax, Invoice, InvoiceForm } from "@/lib/api/types";

export const metadata: Metadata = { title: "Invoice · Kerdos" };
export const instant = false;

async function InvoiceContent({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  let invoice: Invoice;
  let form: InvoiceForm;
  let tax: CounterpartyTax | null = null;
  try {
    [invoice, form] = await Promise.all([getApi().getInvoice(id), getApi().getInvoiceForm(id)]);
    tax = await getApi().getCounterpartyTax(invoice.counterparty_id).catch(() => null);
  } catch (error) {
    return apiErrorView(error);
  }
  const returnTo = `/invoices/${id}`;
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title={`Invoice ${invoice.number}`}
        description={
          <span className="inline-flex flex-wrap items-center gap-2">
            {invoice.counterparty_name}
            <JiniusBadge invoice={invoice} />
            {invoice.jinius_error ? <span className="text-sm text-warning">{invoice.jinius_error}</span> : null}
          </span>
        }
        actions={
          <div className="flex flex-wrap gap-3">
            <Button asChild>
              <Link href="/invoices">All invoices</Link>
            </Button>
            <form action={syncJinius}>
              <input type="hidden" name="returnTo" value={returnTo} />
              <Button type="submit">Sync with Jinius</Button>
            </form>
            <Button asChild>
              <a href={`/export/invoice-pdf/${id}`} target="_blank" rel="noopener">
                Open PDF
              </a>
            </Button>
            <Button asChild variant="primary">
              <a href={`/export/invoice-pdf/${id}?download=1`}>Download PDF</a>
            </Button>
          </div>
        }
      />

      <InvoiceSheet form={form} className="reveal" />

      {tax ? (
        <form action={saveCounterpartyTax} className="reveal mx-auto grid w-full max-w-[820px] gap-4 rounded-lg border border-border bg-surface p-5">
          <div className="grid gap-1">
            <h2 className="text-lg font-semibold">{tax.name} on Jinius</h2>
            <p className="text-sm text-muted">
              Jinius delivers e-invoices only to companies registered there, matched by at least two of VAT number, TIC and registration
              number. Without them the invoice still goes out by email, with the PDF.
              {tax.on_jinius === true ? " Found on Jinius." : tax.on_jinius === false ? " Not deliverable through Jinius yet." : ""}
            </p>
          </div>
          <input type="hidden" name="counterparty_id" value={tax.counterparty_id} />
          <input type="hidden" name="returnTo" value={returnTo} />
          <div className="grid gap-3 sm:grid-cols-3">
            <Labelled label="VAT number"><Input name="vat_number" defaultValue={tax.vat_number} placeholder="10123456X" /></Labelled>
            <Labelled label="TIC (tax id)"><Input name="tax_id" defaultValue={tax.tax_id} placeholder="12345678X" /></Labelled>
            <Labelled label="Registration number"><Input name="reg_number" defaultValue={tax.reg_number} placeholder="HE123456" /></Labelled>
            <Labelled label="Address"><Input name="address" defaultValue={tax.address} /></Labelled>
            <Labelled label="City"><Input name="city" defaultValue={tax.city} /></Labelled>
            <div className="grid grid-cols-2 gap-3">
              <Labelled label="Postcode"><Input name="postcode" defaultValue={tax.postcode} /></Labelled>
              <Labelled label="Country"><Input name="country_code" defaultValue={tax.country_code || "CY"} maxLength={2} /></Labelled>
            </div>
          </div>
          <div>
            <Button type="submit" variant="primary">Save and check on Jinius</Button>
          </div>
        </form>
      ) : null}
    </div>
  );
}

function Labelled({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="grid gap-1 text-sm font-medium">
      {label}
      {children}
    </label>
  );
}

export default function InvoicePage(props: { params: Promise<{ id: string }> }) {
  return (
    <Suspense fallback={<PageFallback />}>
      <InvoiceContent {...props} />
    </Suspense>
  );
}
