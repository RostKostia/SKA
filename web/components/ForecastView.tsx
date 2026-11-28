"use client";

import { useMemo, type CSSProperties } from "react";
import { CategoryFilter, ExcludedNote, useExcluded } from "@/components/CategoryFilter";
import { ForecastChart } from "@/components/ForecastChart";
import { Card } from "@/components/ui/Card";
import { Table, TBody, Td, Th, THead, Tr } from "@/components/ui/Table";
import type { Forecast } from "@/lib/api/types";
import { filterForecast, sortCategories } from "@/lib/categoryFilter";
import { formatDate, formatMoney } from "@/lib/format";

const step = (i: number) => ({ "--i": i }) as CSSProperties;

// The Forecast's chart and table, with categories that can be left out of this page's view.
export function ForecastView({ forecast, initialExcluded }: { forecast: Forecast; initialExcluded: string[] }) {
  const [excluded, setExcluded] = useExcluded(initialExcluded);
  const shown = useMemo(() => filterForecast(forecast, excluded), [forecast, excluded]);
  const categories = useMemo(() => sortCategories([...forecast.events.map((e) => e.category), ...excluded]), [forecast, excluded]);

  return (
    <>
      <div className="reveal grid gap-2" style={step(1)}>
        <CategoryFilter categories={categories} excluded={excluded} onChange={setExcluded} />
        <ExcludedNote excluded={excluded} />
      </div>

      <Card aria-label="Balance forecast" className="reveal grid gap-3" style={step(2)}>
        {excluded.size ? <p className="font-medium">Without them: {shown.headline}</p> : null}
        <ForecastChart forecast={shown} />
      </Card>

      {shown.events.length ? (
        <section aria-labelledby="events-title" className="reveal grid gap-3" style={step(3)}>
          <h2 id="events-title" className="text-base font-semibold">What the forecast counts</h2>
          <Table caption="Money expected in and out">
            <THead>
              <Tr>
                <Th>Date</Th>
                <Th>What</Th>
                <Th>Category</Th>
                <Th className="text-right">Amount</Th>
              </Tr>
            </THead>
            <TBody>
              {shown.events.map((e, i) => (
                <Tr key={`${e.date}-${i}`}>
                  <Td className="whitespace-nowrap">{formatDate(e.date)}</Td>
                  <Th scope="row" className="text-left font-medium normal-case tracking-normal text-foreground">{e.label}</Th>
                  <Td className="whitespace-nowrap text-muted">{e.category}</Td>
                  <Td className={e.amount_cents < 0 ? "whitespace-nowrap text-right text-danger" : "whitespace-nowrap text-right"}>
                    {formatMoney(e.amount_cents, "EUR")}
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        </section>
      ) : excluded.size ? (
        <Card>
          <p className="text-muted">Nothing left in the selected categories.</p>
        </Card>
      ) : null}
    </>
  );
}
