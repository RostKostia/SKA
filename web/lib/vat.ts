import type { TaxCode } from "@/lib/api/types";

// Jinius VAT categories with their rate in hundredths of a percent (1900 = 19%).
export const TAX_CODES: { code: TaxCode; label: string; rate: number; exempt: boolean }[] = [
  { code: "NineteenPercent", label: "19%", rate: 1900, exempt: false },
  { code: "NinePercent", label: "9%", rate: 900, exempt: false },
  { code: "FivePercent", label: "5%", rate: 500, exempt: false },
  { code: "ThreePercent", label: "3%", rate: 300, exempt: false },
  { code: "None", label: "0%", rate: 0, exempt: false },
  { code: "Exempted", label: "Exempt", rate: 0, exempt: true },
  { code: "ReverseCharge", label: "Reverse charge", rate: 0, exempt: true },
  { code: "ExportItem", label: "Export 0%", rate: 0, exempt: true },
  { code: "EeaIntraCommunity", label: "Intra-EU 0%", rate: 0, exempt: true },
  { code: "OutsideVatScope", label: "Out of scope", rate: 0, exempt: true },
];

export const taxInfo = (code: TaxCode) => TAX_CODES.find((t) => t.code === code) ?? TAX_CODES[0];

// The same rounding as the database: net = round(quantity × price), VAT = round(net × rate),
// both half away from zero, per line. Quantities are in thousandths, amounts in cents.
export function lineNet(quantityMilli: number, unitPriceCents: number): number {
  const twice = quantityMilli * unitPriceCents * 2;
  return Math.sign(twice) * Math.floor((Math.abs(twice) + 1000) / 2000);
}

export function lineVat(netCents: number, code: TaxCode): number {
  const rate = taxInfo(code).rate;
  return Math.sign(netCents) * Math.floor((Math.abs(netCents) * rate + 5000) / 10000);
}

export type VatTotals = { net: number; vat: number; total: number; rows: { label: string; base: number; vat: number }[] };

export function vatTotals(lines: { quantityMilli: number; unitPriceCents: number; code: TaxCode }[]): VatTotals {
  const rows = new Map<string, { label: string; base: number; vat: number }>();
  let net = 0;
  let vat = 0;
  for (const l of lines) {
    const n = lineNet(l.quantityMilli, l.unitPriceCents);
    const v = lineVat(n, l.code);
    net += n;
    vat += v;
    const label = taxInfo(l.code).label;
    const row = rows.get(label) ?? { label, base: 0, vat: 0 };
    row.base += n;
    row.vat += v;
    rows.set(label, row);
  }
  return { net, vat, total: net + vat, rows: [...rows.values()] };
}

// "1.5" → 1500 thousandths; "12,50" → 1250 cents.
export const toMilli = (s: string) => Math.round(Number(s.replace(",", ".")) * 1000) || 0;
export const toCents = (s: string) => Math.round(Number(s.replace(",", ".")) * 100) || 0;
