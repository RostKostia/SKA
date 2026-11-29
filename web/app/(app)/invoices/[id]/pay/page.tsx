import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";
import { Star } from "lucide-react";
import { delayBill, payBill } from "@/app/(app)/actions";
import { apiErrorView } from "@/components/ErrorPanel";
import { InvoiceSheet } from "@/components/invoice/InvoiceSheet";
import { JiniusBadge } from "@/components/invoice/JiniusBadge";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/Button";
import { getApi } from "@/lib/api";
import type { Invoice, InvoiceForm, Stars } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";

export const metadata: Metadata = { title: "Pay this invoice · Kerdos" };
export const instant = false;

// "Pay this invoice": a supplier's invoice in the same form as the invoice composer, with the
// balance before and after, and two choices: pay now or decide later.
async function PayContent({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  let invoice: Invoice;
  let form: InvoiceForm;
  let balance: number | null = null;
  let stars: Stars | null = null;
  try {
    [invoice, form] = await Promise.all([getApi().getInvoice(id), getApi().getInvoiceForm(id)]);
    balance = (await getApi().getDashboard().catch(() => null))?.balance_cents ?? null;
    stars = await getApi().getStars().catch(() => null);
  } catch (error) {
    return apiErrorView(error);
  }
  const incoming = invoice.direction === "payable"; // a supplier's bill: money goes out
  const back = incoming ? "/invoices?direction=payable" : "/invoices";
  const open = invoice.status === "sent" && invoice.outstanding_cents > 0;
  const amount = invoice.outstanding_cents;
  // A discount bought with stars takes its share off a bill, and only the rest leaves the account.
  const next = incoming ? stars?.next_discount : null;
  const discount = next ? Math.min(Math.floor((amount * next.percent) / 100), next.max_cents) : 0;
  const toPay = amount - discount;
  const after = balance === null ? null : incoming ? balance - toPay : balance + amount;
  const money = (c: number) => formatMoney(c, invoice.currency || "EUR");
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title="Pay this invoice"
        description={
          <span className="inline-flex flex-wrap items-center gap-2">
            {invoice.number} {incoming ? "from" : "to"} {invoice.counterparty_name}
            <JiniusBadge invoice={invoice} />
          </span>
        }
        actions={
          <Button asChild>
            <Link href={back}>{incoming ? "Back to Payable" : "Back to invoices"}</Link>
          </Button>
        }
      />

      <InvoiceSheet form={form} className="reveal" />

      <section className="reveal mx-auto grid w-full max-w-[820px] gap-4 rounded-lg border border-border bg-surface p-5">
        {open ? (
          <>
            <dl className="grid grid-cols-[1fr_auto] gap-y-1.5 text-sm sm:max-w-md">
              <dt className="text-muted">{incoming ? "To pay" : "To receive"}</dt>
              <dd className="text-right text-lg font-semibold tabular-nums">{money(amount)}</dd>
              {discount > 0 && next ? (
                <>
                  <dt className="text-muted">Star discount ({next.percent}%, up to {money(next.max_cents)})</dt>
                  <dd className="text-right tabular-nums text-success">−{money(discount)}</dd>
                  <dt className="text-muted">You pay</dt>
                  <dd className="text-right text-lg font-semibold tabular-nums">{money(toPay)}</dd>
                </>
              ) : null}
              {incoming ? (
                <>
                  <dt className="text-muted">Stars for paying today</dt>
                  <dd className="flex items-center justify-end gap-1 tabular-nums">
                    {invoice.stars_now > 0 ? (
                      <>
                        <Star className="size-4 fill-warning text-warning" aria-hidden="true" />
                        {invoice.stars_now}
                      </>
                    ) : (
                      <span className="text-muted">none, it is past the due date</span>
                    )}
                  </dd>
                </>
              ) : null}
              {balance !== null && after !== null ? (
                <>
                  <dt className="text-muted">Balance now</dt>
                  <dd className="text-right tabular-nums">{formatMoney(balance, "EUR")}</dd>
                  <dt className="text-muted">Balance after paying</dt>
                  <dd className={`text-right tabular-nums ${after < 0 ? "text-danger" : ""}`}>{formatMoney(after, "EUR")}</dd>
                </>
              ) : (
                <>
                  <dt className="text-muted">Balance</dt>
                  <dd className="text-right">no bank account connected</dd>
                </>
              )}
            </dl>
            <p className="text-sm text-muted">
              {incoming
                ? "Pay now takes the money off your account and marks the bill paid."
                : `Mock: acts as if ${invoice.counterparty_name} paid it now. The money comes into your account and the invoice is paid.`}{" "}
              Mock payments for now: Jinius isn&apos;t called and no email goes out.
            </p>
            <div className="flex flex-wrap gap-3">
              <form action={payBill}>
                <input type="hidden" name="invoice_id" value={invoice.id} />
                <input type="hidden" name="returnTo" value={back} />
                <Button type="submit" variant="primary">
                  Pay now {money(toPay)}
                </Button>
              </form>
              <form action={delayBill}>
                <input type="hidden" name="invoice_id" value={invoice.id} />
                <input type="hidden" name="returnTo" value={back} />
                <Button type="submit">Delay decision</Button>
              </form>
            </div>
          </>
        ) : (
          <p className="text-sm text-muted">Nothing to pay: this invoice is {invoice.display_status.replace("_", " ")}.</p>
        )}
      </section>
    </div>
  );
}

export default function PayInvoicePage(props: { params: Promise<{ id: string }> }) {
  return (
    <Suspense fallback={<PageFallback />}>
      <PayContent {...props} />
    </Suspense>
  );
}
