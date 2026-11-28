import type { Estimate, Forecast, ForecastEvent, Shortfall } from "@/lib/api/types";
import { formatMoneyCompact } from "@/lib/format";

// Category filters on the Forecast and Estimate pages. They only change what that page shows:
// the Overview, warnings and offers always count everything.

export const EXCLUDE_PARAM = "exclude";

// ?exclude=Rent,Tax from the URL.
export function parseExcluded(raw: string | undefined): string[] {
  return (raw ?? "")
    .split(",")
    .map((c) => c.trim())
    .filter(Boolean);
}

export function excludedQuery(excluded: Iterable<string>): string {
  return [...excluded].sort().join(",");
}

// Income first, then spending categories A to Z, Uncategorised last.
export function sortCategories(categories: Iterable<string>): string[] {
  const rank = (c: string) => (c === "Income" ? 0 : c === "Uncategorised" ? 2 : 1);
  return [...new Set(categories)].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

// Running total of amounts by day: total(d) is the sum of every item on day d or earlier.
function runningTotal<T extends { day: number }>(items: T[], amount: (item: T) => number): (day: number) => number {
  const byDay = new Map<number, number>();
  for (const item of items) byDay.set(item.day, (byDay.get(item.day) ?? 0) + amount(item));
  const days = [...byDay.keys()].sort((a, b) => a - b);
  return (day: number) => {
    let total = 0;
    for (const d of days) {
      if (d > day) break;
      total += byDay.get(d)!;
    }
    return total;
  };
}

function shortfallOf(points: { day: number; balance_cents: number }[]): Shortfall | null {
  if (points.length === 0) return null;
  const low = points.reduce((a, b) => (b.balance_cents < a.balance_cents ? b : a));
  if (low.balance_cents >= 0) return null;
  const first = points.find((p) => p.balance_cents < 0)!;
  return { first_negative_day: first.day, lowest_day: low.day, lowest_balance_cents: low.balance_cents, shortfall_cents: -low.balance_cents };
}

// The same wording as the backend's headline.
export function headlineOf(s: Shortfall | null, horizonDays: number): string {
  if (!s) return `No shortfall in the next ${horizonDays} days.`;
  const days = `${s.lowest_day} ${s.lowest_day === 1 ? "day" : "days"}`;
  return `In ${days} you'll be ${formatMoneyCompact(s.shortfall_cents, "EUR")} negative.`;
}

const keep = (excluded: ReadonlySet<string>) => (e: ForecastEvent) => !excluded.has(e.category);

// The Forecast without the excluded categories: events, daily balance, shortfall and headline.
export function filterForecast(f: Forecast, excluded: ReadonlySet<string>): Forecast {
  if (excluded.size === 0) return f;
  const events = f.events.filter(keep(excluded));
  const known = runningTotal(events, (e) => e.amount_cents);
  const points = f.points.map((p) => ({ ...p, balance_cents: f.start_balance_cents + known(p.day) }));
  const shortfall = shortfallOf(points);
  return { ...f, events, points, shortfall, headline: headlineOf(shortfall, f.horizon_days) };
}

// The Estimate without the excluded categories: the Forecast line, the band, the costs and the
// lowest range, all recomputed from the known events and the estimated costs that are left.
export function filterEstimate(e: Estimate, excluded: ReadonlySet<string>): Estimate {
  if (excluded.size === 0) return e;
  const events = e.events.filter(keep(excluded));
  const costs = e.costs.filter((c) => !excluded.has(c.category));
  const covered = e.covered.filter((c) => !excluded.has(c.category));
  const known = runningTotal(events, (ev) => ev.amount_cents);
  const atHigh = runningTotal(costs, (c) => c.high_cents);
  const atLow = runningTotal(costs, (c) => c.low_cents);
  const hard_points = e.hard_points.map((p) => ({ ...p, balance_cents: e.start_balance_cents + known(p.day) }));
  const band = e.band.map((p) => {
    const base = e.start_balance_cents + known(p.day);
    return { ...p, low_cents: base - atHigh(p.day), high_cents: base - atLow(p.day) };
  });
  return { ...e, events, costs, covered, hard_points, band, lowest: lowestRange(band) };
}

// Mirrors the backend: the date and value of the lowest low edge, and the lowest high edge.
export function lowestRange(band: Estimate["band"]): Estimate["lowest"] {
  if (band.length === 0) return null;
  let l = { date: band[0].date, low_cents: band[0].low_cents, high_cents: band[0].high_cents };
  for (const p of band.slice(1)) {
    if (p.low_cents < l.low_cents) l = { ...l, date: p.date, low_cents: p.low_cents };
    if (p.high_cents < l.high_cents) l = { ...l, high_cents: p.high_cents };
  }
  return l;
}
