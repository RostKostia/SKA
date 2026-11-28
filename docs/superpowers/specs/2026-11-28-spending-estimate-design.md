# Spending estimate: design

Status: decisions agreed with the user in a question-by-question session, 2026-11-28. Phase 1 built on branch `prediction-prototype`.

## Intent and why
The hard Forecast only knows money someone typed in or the bank already holds: the balance, payable and receivable invoices, and `cashflows`. It is blind to the owner's normal spending habits (utilities, supplies, the quarterly insurance), so it can say "you're fine" while a usual bill is a week away. The **Estimate** learns those habits from the last 6 months of bank spending and shows a range of where the balance could go.

It is an estimate, not a forecast, and the product says so everywhere. Hard numbers decide; the estimate only advises.

## Goals
- Predict future **spending** per category from bank history, once there are 6 full months of it.
- Show it on its **own page**, as a **range** (lowest probable to highest probable balance), never mixed into the hard Forecast.
- Never count a cost twice: a predicted cost that is already a known bill or cash flow is dropped.
- Catch lumps (quarterly insurance), because lumps are what cause cash gaps.
- Make it obvious that the estimate can be wrong.

## Non-goals
- No income prediction. Income is already covered by unpaid invoices on each client's usual paying day; predicting it too would double count.
- No ML library, model service or new dependency. Six data points per category are too few for a model to beat simple statistics, and the numbers must be checkable by eye.
- The estimate drives nothing else: not the Overview headline, not Chat answers, not alerts, not financing offers.
- No budgets or 80% budget alert (separate planned feature).
- No middle "most likely" line: the band only.

## Decisions
| # | Question | Decision |
|---|---|---|
| 1 | Real ML or statistics | Statistics in SQL. "Predictive" because it learns from history, not because it is a trained model |
| 2 | What it feeds | Its own forecast (hard events + predicted spend). The hard Forecast is unchanged |
| 3 | How to avoid double counting | New `invoices.category`, defaulting from new `counterparties.default_category`; known items cancel predictions in the same category |
| 4 | What "6 months of data" means | Global gate: 6 full **closed** calendar months of bank history on the primary account. A month with no spend in a category counts as €0. No per-category minimum |
| 5 | Amount and day | Rhythm detection: monthly, every _k_ months, or one-off (rules below) |
| 6 | Matching and missed lumps | Window match (± half the rhythm). A predicted cost whose date passed with no payment moves to tomorrow |
| 7 | What drives the app | Hard forecast drives everything. The estimate is only shown |
| 8 | The range | Low and high come from the cheapest and dearest month in history (min / max). Band only |
| 9 | Who sets the category on bank rows | Claude sorts rows into a fixed list; owner rules override Claude. Rules-only when no API key (phase 2) |
| 10 | Horizon | Fixed 90 days |
| 11 | One-off spend | Its max counts **once** in the 90 days, not every month; low edge €0 |
| 12 | What Claude sees | Description, payee name, in/out and a size bucket only. Never IBAN, account, balance or exact amount. Cached per payee (phase 2) |
| 13 | Scope for 29 Nov | Everything except the Claude sorter. The demo runs on the seed's categories |

Fixed category list: `Rent`, `Utilities`, `Software`, `Supplies`, `Insurance`, `Salaries`, `Tax`, `Other`. Uncategorised or unknown categories count as `Other`. Credits (money in) are ignored.

## Rules

Let `d0 = kerdos_today()` and `m0 = date_trunc('month', d0)`. History is the closed months `m0 − 6` to `m0 − 1`, debits only (`amount_cents < 0`) on the primary account.

**Gate.** Ready when the oldest primary-account transaction is on or before `m0 − 6 months`. Otherwise the page and API report `collecting` with `months_needed = 6 − full closed months covered`.

**Per category**, take the 6 monthly totals (zero when no spend) and the *active* months (total > 0).

- **Monthly**: active in all 6 months. One predicted cost per month in the horizon, on the median day of month of that category's transactions (clamped to the month's length). Low / high = min / max monthly total.
- **Every _k_ months** (_k_ = 2 to 5): at least 2 active months, every gap between them exactly _k_, and the next due month (`last active + k`) is not before `m0` (no missed occurrence inside the history). Predicted on the median day, starting in the next due month, then every _k_ months. Low / high = min / max over the active months only.
- **One-off**: anything else. Low = €0, high = its max monthly total, counted **once**, on `d0 + 1` (it could happen any time; the band shows it early). A rhythm of 6 months or more can't be seen in 6 months of data and lands here.

**Late costs.** A predicted date on or before `d0`: if the category already has a debit since half a rhythm before that date, it happened and is dropped. If not, and it is less than half a rhythm late, it moves to `d0 + 1` and is flagged "looks late". More than half a rhythm late: treated as skipped.

**Cancelling by known items.** Known items are payable invoices (`status = 'sent'`, outstanding > 0) and outgoing `cashflows` occurrences, with a category, from `d0` to the horizon plus half a rhythm. Each known item cancels the nearest uncancelled predicted cost in the same category within ± half its rhythm (monthly ±15 days, every _k_ months ±15·_k_ days, one-off: anywhere in the horizon). The known item replaces the predicted cost whole, whatever the amounts. Known items with no category cancel nothing.

**Band.** Start from the same balance as the hard Forecast. Each day:
- `low_cents` = start + hard events (`forecast_events(90)`) + every remaining predicted cost at its **high** amount;
- `high_cents` = the same with every predicted cost at its **low** amount.

**Seed check** (with the seed fix below). Insurance (May, Aug, every 3 months, €600) is due 20 Nov, has no November payment, so it moves to tomorrow as "looks late"; `INS-88213` (Insurance, due 10 Dec) is within ±45 days and cancels it. Rent (monthly, day 1) on 1 Dec is cancelled by the `RENT` bill due `d0 + 4`. Utilities, Software and Supplies stay as predicted ranges.

## Data changes (migration `000010_estimate`)
- `invoices.category text NULL`, checked against the fixed list.
- `counterparties.default_category text NULL`, same check.
- A `BEFORE INSERT` trigger on `invoices` fills a missing category from the counterparty's default. The owner can change it.
- SQL functions next to `forecast_events()`: `estimate_status()`; `estimate_costs(p_horizon_days integer DEFAULT 90)`, every predicted cost with `category`, `rhythm`, `every_months`, `on_date`, `low_cents`, `high_cents`, `late`, and `covered_by` (the known item's label, or null); `estimate_band(...)` (`day`, `on_date`, `low_cents`, `high_cents`). Both return no rows when not ready. The Go API writes the `reason` text and splits covered costs out.
- Bank rows keep their free-text `category`; no constraint (the seed has `Income`).

**Seed (`db/seed/sample.sql`).** Set `Studio Landlord` → `Rent` and `Cyprus Insurance` → `Insurance` as default categories, and the two payable invoices' categories. Add current-month transactions for the monthly categories whose day of month is before today's, so the demo doesn't show every usual bill as "looks late". No insurance row this month, so the late-and-cancelled path stays in the story.

## API
`GET /api/estimate` (documented in `backend/README.md`, mirrored in `web/lib/api/types.ts`):

```json
{
  "status": "ready",              // or "collecting"
  "months_have": 6, "months_needed": 0,
  "as_of": "2026-11-28", "horizon_days": 90,
  "start_balance_cents": 100000,
  "hard_points": [{ "date": "...", "balance_cents": 0 }],   // the hard Forecast, 30 days, same numbers as /api/forecast
  "band": [{ "date": "...", "low_cents": 0, "high_cents": 0 }],
  "costs": [{ "category": "Insurance", "rhythm": "every_months", "every_months": 3,
              "on_date": "...", "low_cents": 60000, "high_cents": 60000, "late": true,
              "reason": "Insurance every 3 months, about €600" }],
  "covered": [{ "category": "Rent", "on_date": "...", "covered_by": "Studio Landlord · Studio rent" }],
  "lowest": { "date": "...", "low_cents": 0, "high_cents": 0 }
}
```

## Web
- New page `/estimate`, nav item **Estimate** after Forecast. The word "forecast" is not used for it.
- Banner at the top, always visible: "This is an estimate, not a forecast. It is built from your last 6 months of bank spending, and real spending can be higher or lower. Warnings and offers in Kerdos use only the Forecast."
- Chart: the estimated range as a shaded band over 90 days, no middle line; the hard Forecast as a solid line for its 30 days; zero line. Legend "Known (Forecast)" and "Estimated range". Tooltip shows "between €X and €Y". The band is told apart by pattern and label, not colour alone.
- Next to the chart: "Lowest balance: between €X and €Y around 14 Dec".
- Table of predicted costs, each with an **Estimated** badge and its reason, "Looks late" where flagged. Below it, "Already covered by a bill" for cancelled ones.
- Collecting state: "The estimate starts once Kerdos has 6 full months of your bank history. N more months to go."
- Overview: one small line linking to the page, "Estimate: lowest balance between €X and €Y. May be wrong." (or the collecting line). Nothing else on Overview changes.

## Tests
- `db/tests`: gate (5 closed months → `collecting`, 1 needed; 6 → ready); rhythm detection (monthly, every 3 months, one-off counted once); late move; cancelling by invoice and by cash flow, including the window edges; band numbers on the seed; and `forecast_points()` unchanged by the migration.
- Go: `/api/estimate` handler test with the pgx driver, like the existing ones.
- Web: `lib/` tests for band shaping and the lowest range; `tests/copy.test.ts` checks the disclaimer is present and the page never calls itself a forecast; contrast test for the band colour.

## Added after the first build: history window
The owner picks how much history the estimate learns from: **6 (default), 12, 18 or 24 months**, on the Estimate page (`?months=`). Migration `000011_estimate_window` adds a `p_months` argument to `estimate_status`, `estimate_costs` and `estimate_band`. The rules above hold with 6 replaced by the window: monthly means spend in every month of the window; every _k_ months allows _k_ from 2 to `min(window − 1, 12)`, so a 24-month window sees yearly bills twice. Windows without enough history are shown but can't be picked. A longer window does not narrow the range (min / max over more months is usually wider); it catches yearly and half-yearly bills. Under the chosen window's history, the page shows the Forecast instead, as for 6 months.

The seed now has 24 months of history, including a yearly provisional tax bill (€2,000, 11 and 23 months ago): the 6-month window doesn't see it, 12 and 18 count it once as a one-off, 24 expects it next month.

## Rule fixes from varied sample data (migration `000012_estimate_rules`)
The seed now has 24 varied months (seasonal electricity, rent and internet price rises, an assistant hired 15 months ago with a 13th salary in December, several purchases a month, ads in some months, a laptop, yearly tax). It showed two weak spots, fixed with the user's agreement:
- **Monthly since start.** A cost is monthly when it was paid every month since it first appeared, at least 3 months, the last closed month included. Before, it had to cover the whole window, so the new salary looked like a one-off on 18 and 24 months.
- **One odd month.** With 12 or more months, a monthly cost's high end is its second-dearest month, so the laptop among the bank charges no longer sets the range for every month. With 6 months the dearest month still counts. Side effect: a predictable once-a-year bump inside a monthly category (the 13th salary) is under-counted in that month.

## Category filters (Forecast and Estimate pages)
Chips above the chart leave categories out of that page's view: Income, each spending category, and Uncategorised. The page recomputes the balance, shortfall, band, lowest point and tables in the browser from the events and estimated costs the API already sends, with the same arithmetic as the database (checked equal on the seed). The filter is kept in the URL (`?exclude=Rent,Tax`). It never changes the Overview, warnings or offers, and the page says so while anything is left out. Each forecast event carries a `category`: Income for money in, else the payable invoice's or cash flow's category (Other when not on the fixed list), or Uncategorised.

## Phase 2 (after the hackathon): category sorter
(The rules table and payee cache moved here from phase 1: nothing reads them before the sorter exists.)
- Migration: `category_rules` (match on description or payee, case-insensitive substring → category, source `owner`) and `payee_categories` (cache per normalised payee, source `claude` or `rules`).
- On bank import, uncategorised debits: owner rules first, then the payee cache, then one batched Claude call per import for the rest. Claude gets only description, payee, in/out and a size bucket (`<€50`, `€50–500`, `>€500`) and must answer from the fixed list.
- When the owner changes a row's category, Kerdos saves it as an owner rule; owner rules always win over Claude.
- With no `ANTHROPIC_API_KEY`, rules only, like chat parsing today (`ai.Rules` vs `ai.Claude`).

## Known limits
- Sporadic but repeating spend (supplies bought 3 times in 6 months on no fixed rhythm) is counted once in 90 days, so the high edge can be too optimistic for it.
- Six data points make min / max sensitive to one odd month.
- Transfers to the owner's own accounts count as spend until the sorter can tell them apart.
- Until phase 2, real BoC rows have no category, so with real data everything lands in `Other` and rhythm detection is weak. The demo uses the seed's categories.
