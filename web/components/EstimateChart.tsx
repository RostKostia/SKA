"use client";

import { useId } from "react";
import { Area, CartesianGrid, ComposedChart, Line, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import type { Estimate } from "@/lib/api/types";
import { niceTicks } from "@/lib/chart";
import { estimateChartData, type EstimateDatum } from "@/lib/estimate";
import { formatDate, formatMoney } from "@/lib/format";

const axisMoney = new Intl.NumberFormat("en-IE", { style: "currency", currency: "EUR", notation: "compact", maximumFractionDigits: 1 });
const shortDate = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
const toShort = (iso: string) => shortDate.format(new Date(`${iso}T00:00:00Z`));

function ChartTooltip({ active, payload }: { active?: boolean; payload?: ReadonlyArray<{ payload?: EstimateDatum }> }) {
  const datum = payload?.[0]?.payload;
  if (!active || !datum) return null;
  const [low, high] = datum.range;
  return (
    <div className="grid gap-1 rounded-md border border-border bg-surface-raised px-3 py-2 text-sm">
      <p className="text-muted">{formatDate(datum.date)}</p>
      <p>
        <span className="text-muted">Estimated: </span>
        <span className="font-semibold">
          {low === high ? formatMoney(low, "EUR") : `between ${formatMoney(low, "EUR")} and ${formatMoney(high, "EUR")}`}
        </span>
      </p>
      {datum.hard !== undefined ? (
        <p>
          <span className="text-muted">Forecast: </span>
          <span className="font-semibold">{formatMoney(datum.hard, "EUR")}</span>
        </p>
      ) : null}
    </div>
  );
}

function Legend({ hatch }: { hatch: string }) {
  return (
    <ul className="flex flex-wrap gap-x-6 gap-y-2 text-sm text-muted" aria-hidden="true">
      <li className="flex items-center gap-2">
        <span className="inline-block h-0.5 w-6 bg-accent" /> Known (Forecast, 30 days)
      </li>
      <li className="flex items-center gap-2">
        <svg width="24" height="12" className="rounded-sm border border-dashed border-info">
          <rect width="24" height="12" fill={`url(#${hatch})`} />
        </svg>
        Estimated range (90 days)
      </li>
    </ul>
  );
}

// The estimated balance as a hatched band (no middle line: it is a range, not a promise), with the
// hard Forecast as a solid line on top for the days it covers.
export function EstimateChart({ estimate }: { estimate: Estimate }) {
  const id = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const hatch = `${id}-hatch`;
  const data = estimateChartData(estimate);
  if (data.length === 0) return <p className="text-muted">No estimate yet.</p>;

  const values = data.flatMap((d) => (d.hard === undefined ? d.range : [...d.range, d.hard]));
  const ticks = niceTicks(Math.min(...values), Math.max(...values));
  const label = estimate.lowest
    ? `Estimated balance range for the next ${estimate.horizon_days} days. Lowest between ${formatMoney(estimate.lowest.low_cents, "EUR")} and ${formatMoney(estimate.lowest.high_cents, "EUR")} around ${formatDate(estimate.lowest.date)}.`
    : `Estimated balance range for the next ${estimate.horizon_days} days.`;

  return (
    <div className="grid gap-4">
      <svg width="0" height="0" className="absolute">
        <defs>
          <pattern id={hatch} width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <rect width="6" height="6" fill="var(--info)" fillOpacity={0.12} />
            <line x1="0" y1="0" x2="0" y2="6" stroke="var(--info)" strokeOpacity={0.55} strokeWidth={1.5} />
          </pattern>
        </defs>
      </svg>
      <Legend hatch={hatch} />
      <div role="img" aria-label={label}>
        <ResponsiveContainer width="100%" height={320}>
          <ComposedChart data={data} margin={{ top: 16, right: 16, bottom: 0, left: 0 }}>
            <CartesianGrid stroke="var(--border)" strokeDasharray="2 4" vertical={false} />
            <XAxis
              dataKey="date"
              tickFormatter={toShort}
              tick={{ fill: "var(--muted)", fontSize: 12 }}
              axisLine={{ stroke: "var(--border)" }}
              tickLine={false}
              minTickGap={32}
            />
            <YAxis
              width={64}
              tickFormatter={(cents: number) => axisMoney.format(cents / 100)}
              tick={{ fill: "var(--muted)", fontSize: 12 }}
              axisLine={false}
              tickLine={false}
              ticks={ticks}
              domain={[ticks[0], ticks[ticks.length - 1]]}
            />
            <Tooltip content={(props) => <ChartTooltip {...props} />} cursor={{ stroke: "var(--muted)", strokeDasharray: "3 3" }} />
            <ReferenceLine y={0} stroke="var(--muted)" strokeDasharray="5 4" />
            <Area
              type="monotone"
              dataKey="range"
              stroke="var(--info)"
              strokeDasharray="4 3"
              strokeWidth={1.5}
              fill={`url(#${hatch})`}
              isAnimationActive={false}
            />
            <Line
              type="monotone"
              dataKey="hard"
              stroke="var(--accent)"
              strokeWidth={2.5}
              dot={false}
              connectNulls={false}
              isAnimationActive={false}
            />
          </ComposedChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}
