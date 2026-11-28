"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useMemo, type CSSProperties } from "react";
import { CategoryFilter, ExcludedNote, useExcluded } from "@/components/CategoryFilter";
import { EstimateChart } from "@/components/EstimateChart";
import { Badge } from "@/components/ui/Badge";
import { Card } from "@/components/ui/Card";
import { Table, TBody, Td, Th, THead, Tr } from "@/components/ui/Table";
import type { Estimate } from "@/lib/api/types";
import { EXCLUDE_PARAM, filterEstimate, sortCategories } from "@/lib/categoryFilter";
import { between, costAmount, estimateDisclaimer, historyChoices } from "@/lib/estimate";
import { formatDate } from "@/lib/format";

const step = (i: number) => ({ "--i": i }) as CSSProperties;

// How much bank history the estimate learns from. Windows without enough history are shown but
// can't be picked. Links keep the category filter that is in the URL.
export function HistoryPicker({ estimate }: { estimate: Pick<Estimate, "months_have" | "history_months"> }) {
  const exclude = useSearchParams().get(EXCLUDE_PARAM);
  const href = (months: number) => {
    const params = new URLSearchParams();
    if (months !== 6) params.set("months", String(months));
    if (exclude) params.set(EXCLUDE_PARAM, exclude);
    const query = params.toString();
    return query ? `/estimate?${query}` : "/estimate";
  };
  return (
    <nav aria-label="History used" className="reveal flex flex-wrap items-center gap-3" style={step(0)}>
      <span className="text-sm text-muted">Learn from the last</span>
      <ul className="flex overflow-hidden rounded-md border border-border">
        {historyChoices(estimate).map(({ months, available }) => {
          const current = months === estimate.history_months;
          const base = "block px-3 py-1.5 text-sm tabular";
          return (
            <li key={months} className="border-l border-border first:border-l-0">
              {available ? (
                <Link
                  href={href(months)}
                  aria-current={current ? "page" : undefined}
                  className={current ? `${base} bg-accent font-semibold text-background` : `${base} hover:bg-surface-raised`}
                >
                  {months} months
                </Link>
              ) : (
                <span
                  aria-disabled="true"
                  title={`Needs ${months} months of bank history. Kerdos has ${estimate.months_have}.`}
                  className={current ? `${base} bg-surface-raised text-muted` : `${base} cursor-not-allowed text-muted/60`}
                >
                  {months} months
                </span>
              )}
            </li>
          );
        })}
      </ul>
      <span className="text-sm text-muted">Longer history catches yearly bills, but the range is often wider.</span>
    </nav>
  );
}

function Disclaimer({ months }: { months: number }) {
  return (
    <Card role="note" aria-label="About this estimate" className="reveal border-warning/40 bg-warning/10" style={step(1)}>
      <p className="max-w-prose">
        {estimateDisclaimer(months)}{" "}
        <Link href="/forecast" className="font-medium text-accent underline underline-offset-4">
          See the Forecast
        </Link>
      </p>
    </Card>
  );
}

// The ready estimate: history picker, disclaimer, category filter, chart and tables.
export function EstimateView({ estimate, initialExcluded }: { estimate: Estimate; initialExcluded: string[] }) {
  const [excluded, setExcluded] = useExcluded(initialExcluded);
  const shown = useMemo(() => filterEstimate(estimate, excluded), [estimate, excluded]);
  const categories = useMemo(
    () =>
      sortCategories([
        ...estimate.events.map((e) => e.category),
        ...estimate.costs.map((c) => c.category),
        ...estimate.covered.map((c) => c.category),
        ...excluded,
      ]),
    [estimate, excluded],
  );

  return (
    <>
      <HistoryPicker estimate={estimate} />
      <Disclaimer months={estimate.history_months} />

      <div className="reveal grid gap-2" style={step(2)}>
        <CategoryFilter categories={categories} excluded={excluded} onChange={setExcluded} />
        <ExcludedNote excluded={excluded} />
      </div>

      <Card aria-label="Estimated balance range" className="reveal grid gap-4" style={step(3)}>
        {shown.lowest ? (
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <p className="text-sm text-muted">Lowest balance{excluded.size ? " without them" : ""}</p>
            <p className={shown.lowest.low_cents < 0 ? "tabular text-2xl font-semibold text-danger" : "tabular text-2xl font-semibold"}>
              {between(shown.lowest.low_cents, shown.lowest.high_cents)}
            </p>
            <p className="text-sm text-muted">around {formatDate(shown.lowest.date)}</p>
          </div>
        ) : null}
        <EstimateChart estimate={shown} />
      </Card>

      <section aria-labelledby="costs-title" className="reveal grid gap-3" style={step(4)}>
        <h2 id="costs-title" className="text-base font-semibold">Usual spending the estimate adds</h2>
        {shown.costs.length === 0 ? (
          <Card>
            <p className="text-muted">
              {excluded.size ? "No estimated spending in the selected categories." : "No usual spending found beyond what the Forecast already knows."}
            </p>
          </Card>
        ) : (
          <Table caption={`Estimated spending, from your last ${estimate.history_months} months`}>
            <THead>
              <Tr>
                <Th>Date</Th>
                <Th>Why</Th>
                <Th className="text-right">Amount</Th>
                <Th>Status</Th>
              </Tr>
            </THead>
            <TBody>
              {shown.costs.map((c, i) => (
                <Tr key={`${c.date}-${c.category}-${i}`}>
                  <Td className="whitespace-nowrap">{formatDate(c.date)}</Td>
                  <Th scope="row" className="text-left font-medium normal-case tracking-normal text-foreground">{c.reason}</Th>
                  <Td className="whitespace-nowrap text-right text-danger">−{costAmount(c)}</Td>
                  <Td className="whitespace-nowrap">
                    <span className="flex flex-wrap gap-1">
                      <Badge tone="info">Estimated</Badge>
                      {c.late ? <Badge tone="warning">Looks late</Badge> : null}
                    </span>
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        )}
      </section>

      {shown.covered.length ? (
        <section aria-labelledby="covered-title" className="reveal grid gap-3" style={step(5)}>
          <h2 id="covered-title" className="text-base font-semibold">Already covered by a known bill</h2>
          <p className="text-sm text-muted">The Forecast already counts these, so the estimate does not count them again.</p>
          <Table caption="Usual spending replaced by a known bill or cash flow">
            <THead>
              <Tr>
                <Th>Expected around</Th>
                <Th>Category</Th>
                <Th>Covered by</Th>
              </Tr>
            </THead>
            <TBody>
              {shown.covered.map((c, i) => (
                <Tr key={`${c.date}-${c.category}-${i}`}>
                  <Td className="whitespace-nowrap">{formatDate(c.date)}</Td>
                  <Th scope="row" className="text-left font-medium normal-case tracking-normal text-foreground">{c.category}</Th>
                  <Td>{c.covered_by}</Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        </section>
      ) : null}
    </>
  );
}
