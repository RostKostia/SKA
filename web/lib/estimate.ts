import type { Estimate, EstimateCost } from "@/lib/api/types";
import { formatDate, formatMoneyCompact } from "@/lib/format";

// The history lengths, in months, the owner can choose. The backend refuses anything else.
export const HISTORY_OPTIONS = [6, 12, 18, 24] as const;
export const DEFAULT_HISTORY = 6;

// ?months= from the URL, or the default when it is missing or not one of the options.
export function parseHistory(raw: string | undefined): number {
  const n = Number(raw);
  return (HISTORY_OPTIONS as readonly number[]).includes(n) ? n : DEFAULT_HISTORY;
}

// Each option, and whether there is enough bank history for it yet.
export function historyChoices(e: Pick<Estimate, "months_have">): { months: number; available: boolean }[] {
  return HISTORY_OPTIONS.map((months) => ({ months, available: e.months_have >= months }));
}

// Shown at the top of the Estimate page whenever estimated numbers are on screen. The estimate is
// advice; the Forecast decides.
export function estimateDisclaimer(months: number): string {
  return `This is an estimate, not a forecast. It is built from your last ${months} months of bank spending, and real spending can be higher or lower. Warnings and offers in Kerdos use only the Forecast.`;
}

export type EstimateDatum = { date: string; range: [number, number]; hard?: number };

// One row per day of the band, with the hard Forecast's balance on the days it covers.
export function estimateChartData(e: Estimate): EstimateDatum[] {
  const hard = new Map(e.hard_points.map((p) => [p.date, p.balance_cents]));
  return e.band.map((p) => {
    const datum: EstimateDatum = { date: p.date, range: [p.low_cents, p.high_cents] };
    const balance = hard.get(p.date);
    if (balance !== undefined) datum.hard = balance;
    return datum;
  });
}

const money = (cents: number) => formatMoneyCompact(cents, "EUR");

export function between(low: number, high: number): string {
  return low === high ? `about ${money(low)}` : `between ${money(low)} and ${money(high)}`;
}

export function collectingText(e: Pick<Estimate, "months_needed" | "history_months">): string {
  const n = e.months_needed;
  return `The ${e.history_months}-month estimate starts once Kerdos has ${e.history_months} full months of your bank history. ${n} more ${n === 1 ? "month" : "months"} to go.`;
}

// The one line the Overview shows. Null when there is nothing to say.
export function overviewEstimateLine(e: Estimate): string | null {
  if (e.status === "collecting") return collectingText(e);
  if (!e.lowest) return null;
  return `Estimate: lowest balance ${between(e.lowest.low_cents, e.lowest.high_cents)} around ${formatDate(e.lowest.date)}. It may be wrong.`;
}

export function costAmount(c: Pick<EstimateCost, "low_cents" | "high_cents">): string {
  return c.low_cents === c.high_cents ? money(c.high_cents) : `${money(c.low_cents)} to ${money(c.high_cents)}`;
}
