import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const root = fileURLToPath(new URL("..", import.meta.url));
const page = readFileSync(`${root}app/(app)/estimate/page.tsx`, "utf8");
const view = readFileSync(`${root}components/EstimateView.tsx`, "utf8");
const chart = readFileSync(`${root}components/EstimateChart.tsx`, "utf8");

describe("the Estimate page tells the owner it can be wrong", () => {
  it("shows the disclaimer with the estimated numbers", () => {
    expect(view.match(/<Disclaimer months=/g)).toHaveLength(1);
  });

  it("is titled Estimate, never Forecast", () => {
    expect(page).toMatch(/title: "Estimate · Kerdos"/);
    expect(page).not.toMatch(/title="[^"]*[Ff]orecast/);
  });

  it("marks every predicted cost as estimated", () => {
    expect(view).toMatch(/<Badge tone="info">Estimated<\/Badge>/);
  });

  it("shows the Forecast, not estimated numbers, before there is enough history", () => {
    const collecting = page.slice(page.indexOf('status === "collecting"'), page.indexOf("<EstimateView "));
    expect(collecting).toMatch(/getForecast\(30\)/);
    expect(collecting).toMatch(/<ForecastView /);
    expect(collecting).not.toMatch(/<EstimateChart /);
  });

  it("lets the owner pick the history in both states", () => {
    expect(page).toMatch(/<HistoryPicker estimate=/);
    expect(view).toMatch(/<HistoryPicker estimate=/);
  });

  it("says when categories are left out", () => {
    expect(view).toMatch(/<ExcludedNote excluded=/);
  });

  it("draws a range with no middle line", () => {
    expect(chart).toMatch(/dataKey="range"/);
    expect(chart).not.toMatch(/dataKey="(mid|likely|expected)"/);
  });
});
