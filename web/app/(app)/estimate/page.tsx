import type { Metadata } from "next";
import Link from "next/link";
import { Suspense, type CSSProperties } from "react";
import { apiErrorView } from "@/components/ErrorPanel";
import { EstimateView, HistoryPicker } from "@/components/EstimateView";
import { ForecastView } from "@/components/ForecastView";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { Card } from "@/components/ui/Card";
import { getApi } from "@/lib/api";
import { EXCLUDE_PARAM, parseExcluded } from "@/lib/categoryFilter";
import { collectingText, parseHistory } from "@/lib/estimate";

export const metadata: Metadata = { title: "Estimate · Kerdos" };

// Behind the session-reading shell, so this page blocks on the server instead of prerendering instantly.
export const instant = false;

const step = (i: number) => ({ "--i": i }) as CSSProperties;

type Params = Record<string, string | string[] | undefined>;
const one = (value: string | string[] | undefined) => (Array.isArray(value) ? value[0] : value);

async function EstimateContent({ searchParams }: { searchParams: Promise<Params> }) {
  const params = await searchParams;
  const months = parseHistory(one(params.months));
  const excluded = parseExcluded(one(params[EXCLUDE_PARAM]));
  let estimate;
  try {
    estimate = await getApi().getEstimate(months);
  } catch (error) {
    return apiErrorView(error);
  }

  // Not enough history yet: show the Forecast (known money only) instead of an empty page.
  if (estimate.status === "collecting") {
    let forecast;
    try {
      forecast = await getApi().getForecast(30);
    } catch (error) {
      return apiErrorView(error);
    }
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        <PageHeader
          title="Estimate"
          description={`${collectingText(estimate)} So far: ${estimate.months_have} of ${estimate.history_months} months.`}
        />
        <HistoryPicker estimate={estimate} />
        <Card role="note" className="reveal" style={step(1)}>
          <p className="max-w-prose">
            Until then, this page shows the Forecast: only money Kerdos already knows about (bank balance, bills, unpaid
            invoices and known cash flows), with no estimated spending.{" "}
            <Link href="/forecast" className="font-medium text-accent underline underline-offset-4">
              Open the Forecast
            </Link>
          </p>
        </Card>
        <ForecastView forecast={forecast} initialExcluded={excluded} />
      </div>
    );
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader title="Estimate" description={estimate.method} />
      <EstimateView estimate={estimate} initialExcluded={excluded} />
    </div>
  );
}

export default function EstimatePage(props: { searchParams: Promise<Params> }) {
  return (
    <Suspense fallback={<PageFallback />}>
      <EstimateContent {...props} />
    </Suspense>
  );
}
