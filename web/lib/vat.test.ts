import { describe, expect, it } from "vitest";
import { lineNet, lineVat, toCents, toMilli, vatTotals } from "./vat";

describe("VAT, as the database computes it", () => {
  it("rounds per line, half away from zero", () => {
    expect(lineNet(1500, 333)).toBe(500); // 4.995 → 5.00
    expect(lineVat(12000, "NineteenPercent")).toBe(2280);
    expect(lineVat(50, "NineteenPercent")).toBe(10); // 9.5 → 10
    expect(lineVat(11111, "NinePercent")).toBe(1000);
    expect(lineVat(5000, "Exempted")).toBe(0);
  });

  it("sums the lines and groups VAT by rate", () => {
    const t = vatTotals([
      { quantityMilli: 3000, unitPriceCents: 4000, code: "NineteenPercent" },
      { quantityMilli: 1500, unitPriceCents: 333, code: "FivePercent" },
      { quantityMilli: 1000, unitPriceCents: 5000, code: "Exempted" },
    ]);
    expect(t).toMatchObject({ net: 17500, vat: 2305, total: 19805 });
    expect(t.rows.map((r) => r.label)).toEqual(["19%", "5%", "Exempt"]);
  });

  it("reads typed numbers", () => {
    expect(toMilli("1,5")).toBe(1500);
    expect(toCents("12.34")).toBe(1234);
    expect(toCents("x")).toBe(0);
  });
});
