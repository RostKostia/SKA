import { describe, expect, it } from "vitest";
import type { Estimate } from "@/lib/api/types";
import {
  between,
  collectingText,
  costAmount,
  estimateChartData,
  estimateDisclaimer,
  historyChoices,
  overviewEstimateLine,
  parseHistory,
} from "./estimate";

const base: Estimate = {
  status: "ready",
  history_months: 6,
  history_options: [6, 12, 18, 24],
  months_have: 6,
  months_needed: 0,
  today: "2026-11-28",
  horizon_days: 90,
  start_balance_cents: 100000,
  hard_points: [
    { day: 0, date: "2026-11-28", balance_cents: 100000 },
    { day: 1, date: "2026-11-29", balance_cents: 90000 },
  ],
  events: [],
  band: [
    { day: 0, date: "2026-11-28", low_cents: 100000, high_cents: 100000 },
    { day: 1, date: "2026-11-29", low_cents: 80000, high_cents: 85000 },
    { day: 2, date: "2026-11-30", low_cents: -20000, high_cents: 5000 },
  ],
  costs: [],
  covered: [],
  lowest: { date: "2026-11-30", low_cents: -20000, high_cents: 5000 },
  method: "",
};

describe("estimate", () => {
  it("puts the hard forecast only on the days it covers", () => {
    const data = estimateChartData(base);
    expect(data).toHaveLength(3);
    expect(data[1]).toEqual({ date: "2026-11-29", range: [80000, 85000], hard: 90000 });
    expect(data[2].hard).toBeUndefined();
  });

  it("says the overview line is an estimate that may be wrong", () => {
    const line = overviewEstimateLine(base)!;
    expect(line).toMatch(/^Estimate: lowest balance between /);
    expect(line).toMatch(/may be wrong\.$/);
  });

  it("counts the months still needed", () => {
    expect(collectingText({ months_needed: 1, history_months: 6 })).toMatch(/6 full months.*1 more month to go/);
    expect(collectingText({ months_needed: 4, history_months: 12 })).toMatch(/^The 12-month estimate.*4 more months to go/);
    expect(overviewEstimateLine({ ...base, status: "collecting", months_needed: 2, lowest: null })).toMatch(/2 more months/);
  });

  it("shows one amount when low and high agree", () => {
    expect(between(60000, 60000)).toMatch(/^about /);
    expect(costAmount({ low_cents: 60000, high_cents: 60000 })).not.toMatch(/ to /);
    expect(costAmount({ low_cents: 9500, high_cents: 12400 })).toMatch(/ to /);
  });

  it("never calls itself a forecast, except to say it is not one", () => {
    expect(estimateDisclaimer(6)).toMatch(/^This is an estimate, not a forecast\./);
    expect(estimateDisclaimer(6)).toMatch(/can be higher or lower/);
    expect(estimateDisclaimer(24)).toMatch(/last 24 months/);
  });

  it("only accepts 6, 12, 18 or 24 months of history", () => {
    expect(parseHistory("12")).toBe(12);
    expect(parseHistory("24")).toBe(24);
    expect(parseHistory(undefined)).toBe(6);
    expect(parseHistory("9")).toBe(6);
    expect(parseHistory("abc")).toBe(6);
  });

  it("offers only the windows there is enough history for", () => {
    expect(historyChoices({ months_have: 13 })).toEqual([
      { months: 6, available: true },
      { months: 12, available: true },
      { months: 18, available: false },
      { months: 24, available: false },
    ]);
  });
});
