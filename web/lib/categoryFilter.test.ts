import { describe, expect, it } from "vitest";
import type { Estimate, Forecast, ForecastEvent } from "@/lib/api/types";
import { excludedQuery, filterEstimate, filterForecast, headlineOf, parseExcluded, sortCategories } from "./categoryFilter";

const ev = (day: number, amount_cents: number, category: string): ForecastEvent => ({
  day,
  date: `2026-12-${String(day + 1).padStart(2, "0")}`,
  amount_cents,
  kind: amount_cents > 0 ? "receivable" : "payable",
  label: category,
  invoice_id: null,
  cashflow_id: null,
  category,
});
const days = (n: number) => Array.from({ length: n + 1 }, (_, day) => ({ day, date: `2026-12-${String(day + 1).padStart(2, "0")}` }));

const events = [ev(1, 30000, "Income"), ev(2, -150000, "Rent"), ev(4, -60000, "Insurance")];
const forecast: Forecast = {
  today: "2026-12-01",
  horizon_days: 5,
  start_balance_cents: 100000,
  points: days(5).map((d) => ({ ...d, balance_cents: 100000 + events.filter((e) => e.day <= d.day).reduce((s, e) => s + e.amount_cents, 0) })),
  events,
  shortfall: { first_negative_day: 2, lowest_day: 4, lowest_balance_cents: -80000, shortfall_cents: 80000 },
  headline: "In 4 days you'll be €800 negative.",
  method: "",
};

describe("category filter", () => {
  it("reads and writes the URL list", () => {
    expect(parseExcluded("Rent, Tax,,")).toEqual(["Rent", "Tax"]);
    expect(parseExcluded(undefined)).toEqual([]);
    expect(excludedQuery(new Set(["Tax", "Rent"]))).toBe("Rent,Tax");
  });

  it("orders Income first and Uncategorised last", () => {
    expect(sortCategories(["Rent", "Uncategorised", "Income", "Insurance", "Rent"])).toEqual(["Income", "Insurance", "Rent", "Uncategorised"]);
  });

  it("changes nothing with no exclusions", () => {
    expect(filterForecast(forecast, new Set())).toBe(forecast);
  });

  it("recomputes the forecast to match the backend when nothing it has is excluded", () => {
    const same = filterForecast(forecast, new Set(["Tax"]));
    expect(same.points).toEqual(forecast.points);
    expect(same.shortfall).toEqual(forecast.shortfall);
    expect(same.headline).toBe(forecast.headline);
  });

  it("drops a category from the balance, the shortfall and the table", () => {
    const noRent = filterForecast(forecast, new Set(["Rent"]));
    expect(noRent.events.map((e) => e.category)).toEqual(["Income", "Insurance"]);
    expect(noRent.points.at(-1)!.balance_cents).toBe(70000);
    expect(noRent.shortfall).toBeNull();
    expect(noRent.headline).toBe("No shortfall in the next 5 days.");
  });

  it("uses the backend's headline wording", () => {
    expect(headlineOf({ first_negative_day: 1, lowest_day: 1, lowest_balance_cents: -5000, shortfall_cents: 5000 }, 30)).toBe(
      "In 1 day you'll be €50 negative.",
    );
  });

  it("recomputes the estimate band from known events and estimated costs", () => {
    const estimate: Estimate = {
      status: "ready",
      history_months: 6,
      history_options: [6, 12, 18, 24],
      months_have: 6,
      months_needed: 0,
      today: "2026-12-01",
      horizon_days: 5,
      start_balance_cents: 100000,
      hard_points: forecast.points.slice(0, 3),
      events,
      band: [],
      costs: [
        { day: 3, date: "2026-12-04", category: "Utilities", rhythm: "monthly", every_months: 1, low_cents: 9000, high_cents: 12000, late: false, reason: "" },
        { day: 5, date: "2026-12-06", category: "Rent", rhythm: "monthly", every_months: 1, low_cents: 150000, high_cents: 150000, late: false, reason: "" },
      ],
      covered: [{ date: "2026-12-03", category: "Rent", covered_by: "Landlord" }],
      lowest: null,
      method: "",
    };
    // What the backend would send: known balance minus costs at their highest (low) and lowest (high).
    estimate.band = forecast.points.map((p) => {
      const costsUpTo = estimate.costs.filter((c) => c.day <= p.day);
      return {
        day: p.day,
        date: p.date,
        low_cents: p.balance_cents - costsUpTo.reduce((s, c) => s + c.high_cents, 0),
        high_cents: p.balance_cents - costsUpTo.reduce((s, c) => s + c.low_cents, 0),
      };
    });

    expect(filterEstimate(estimate, new Set(["Tax"])).band).toEqual(estimate.band);

    const noRent = filterEstimate(estimate, new Set(["Rent"]));
    expect(noRent.costs.map((c) => c.category)).toEqual(["Utilities"]);
    expect(noRent.covered).toEqual([]);
    expect(noRent.band.at(-1)).toMatchObject({ low_cents: 100000 + 30000 - 60000 - 12000, high_cents: 100000 + 30000 - 60000 - 9000 });
    expect(noRent.hard_points.at(-1)!.balance_cents).toBe(130000);
    expect(noRent.lowest).toMatchObject({ low_cents: 58000, high_cents: 61000 });
  });
});
