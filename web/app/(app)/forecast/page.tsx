import type { Metadata } from "next";
import { Suspense } from "react";
import { acceptOffer } from "@/app/(app)/actions";
import { apiErrorView } from "@/components/ErrorPanel";
import { ForecastView } from "@/components/ForecastView";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardTitle } from "@/components/ui/Card";
import { getApi } from "@/lib/api";
import type { Offer } from "@/lib/api/types";
import { EXCLUDE_PARAM, parseExcluded } from "@/lib/categoryFilter";
import { formatDate, formatMoney, formatMoneyCompact } from "@/lib/format";

export const metadata: Metadata = { title: "Forecast · Kerdos" };

// Behind the session-reading shell, so this page blocks on the server instead of prerendering instantly.
export const instant = false;

type Params = Record<string, string | string[] | undefined>;
const one = (value: string | string[] | undefined) => (Array.isArray(value) ? value[0] : value) ?? "";

function OfferPanel({ offer }: { offer: Offer }) {
  return (
    <Card aria-labelledby="offer-title" className="reveal border-accent/40" style={{ "--i": 2 } as React.CSSProperties}>
      <CardContent>
        <CardTitle id="offer-title" className="text-lg">Get {formatMoneyCompact(offer.amount_cents, "EUR")} now</CardTitle>
        <p>
          {offer.product === "invoice_financing" ? "An advance against your unpaid invoices" : "An overdraft"}, fee{" "}
          {formatMoneyCompact(offer.fee_cents, "EUR")}
          {offer.repayment_date ? `, repaid by ${formatDate(offer.repayment_date)}` : ""}. Invoices that back it stop getting reminders.
        </p>
        {offer.invoices.length ? (
          <ul className="grid list-disc gap-1 pl-5 text-sm">
            {offer.invoices.map((i) => (
              <li key={i.invoice_id}>
                {i.client}, {i.number}: {formatMoneyCompact(i.outstanding_cents, "EUR")}
              </li>
            ))}
          </ul>
        ) : null}
        {offer.note ? <p className="text-sm text-muted">{offer.note}</p> : null}
        {offer.status === "offered" ? (
          <form action={acceptOffer}>
            <input type="hidden" name="id" value={offer.id} />
            <input type="hidden" name="returnTo" value="/forecast" />
            <Button variant="primary" type="submit">Accept {formatMoneyCompact(offer.amount_cents, "EUR")}</Button>
          </form>
        ) : (
          <p>This offer is {offer.status}.</p>
        )}
      </CardContent>
    </Card>
  );
}

async function ForecastPageContent({ searchParams }: { searchParams: Promise<Params> }) {
  const params = await searchParams;
  const offerId = one(params.offer);
  const api = getApi();
  let data;
  try {
    data = await Promise.all([api.getForecast(30), offerId ? api.getOffer(offerId) : Promise.resolve(null)]);
  } catch (error) {
    return apiErrorView(error);
  }
  const [forecast, offer] = data;

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title={forecast.headline}
        description={
          <>
            Available now: {formatMoney(forecast.start_balance_cents, "EUR")}. {forecast.method}
          </>
        }
      />

      <ForecastView forecast={forecast} initialExcluded={parseExcluded(one(params[EXCLUDE_PARAM]))} />

      {offer ? <OfferPanel offer={offer} /> : null}
    </div>
  );
}

export default function ForecastPage(props: { searchParams: Promise<Params> }) {
  return (
    <Suspense fallback={<PageFallback />}>
      <ForecastPageContent {...props} />
    </Suspense>
  );
}
