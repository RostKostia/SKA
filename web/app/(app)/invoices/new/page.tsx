import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";
import { apiErrorView } from "@/components/ErrorPanel";
import { InvoiceComposer } from "@/components/invoice/InvoiceComposer";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/Button";
import { getApi } from "@/lib/api";
import type { Counterparty } from "@/lib/api/types";

export const metadata: Metadata = { title: "New invoice · Kerdos" };
export const instant = false;

async function NewInvoiceContent() {
  let clients: Counterparty[];
  try {
    clients = await getApi().listCounterparties();
  } catch (error) {
    return apiErrorView(error);
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title="New invoice"
        description="Each line has its own VAT rate. The serial number is given when you send."
        actions={
          <Button asChild>
            <Link href="/invoices">All invoices</Link>
          </Button>
        }
      />
      <InvoiceComposer clients={clients} />
    </div>
  );
}

export default function NewInvoicePage() {
  return (
    <Suspense fallback={<PageFallback />}>
      <NewInvoiceContent />
    </Suspense>
  );
}
