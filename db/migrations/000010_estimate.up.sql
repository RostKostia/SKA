-- Spending estimate (docs/superpowers/specs/2026-11-28-spending-estimate-design.md).
-- Learns the owner's usual spending per category from 6 full months of bank history and gives a
-- range for the balance over 90 days. It never feeds the hard forecast: forecast_events(),
-- forecast_points() and forecast_shortfall() are unchanged. Hard numbers decide; the estimate
-- only advises.

BEGIN;

-- The fixed list of spending categories. Bank rows keep free text; anything else counts as Other.
CREATE FUNCTION kerdos_spend_categories() RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
    SELECT ARRAY['Rent', 'Utilities', 'Software', 'Supplies', 'Insurance', 'Salaries', 'Tax', 'Other'];
$$;

-- Bills you owe carry a category, so a known bill can stand in for the predicted cost it replaces.
ALTER TABLE invoices ADD COLUMN category text
    CHECK (category IS NULL OR category = ANY (kerdos_spend_categories()));
ALTER TABLE counterparties ADD COLUMN default_category text
    CHECK (default_category IS NULL OR default_category = ANY (kerdos_spend_categories()));

-- A new bill with no category takes its supplier's default. The owner can change it afterwards.
CREATE FUNCTION invoices_default_category() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.category IS NULL THEN
        SELECT default_category INTO NEW.category FROM counterparties WHERE id = NEW.counterparty_id;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER invoices_default_category BEFORE INSERT ON invoices
    FOR EACH ROW EXECUTE FUNCTION invoices_default_category();

-- Ready once the primary account's history covers 6 full closed calendar months.
CREATE FUNCTION estimate_status()
RETURNS TABLE (ready boolean, months_have integer, months_needed integer)
LANGUAGE sql STABLE AS $$
    WITH t AS (SELECT date_trunc('month', kerdos_today())::date AS m0),
    o AS (SELECT min(bt.booked_date) AS oldest
          FROM bank_transactions bt JOIN bank_accounts a ON a.id = bt.bank_account_id AND a.is_primary),
    f AS (SELECT CASE WHEN o.oldest IS NULL THEN NULL
                      WHEN o.oldest = date_trunc('month', o.oldest)::date THEN o.oldest
                      ELSE (date_trunc('month', o.oldest) + interval '1 month')::date END AS first_full
          FROM o),
    c AS (SELECT CASE WHEN f.first_full IS NULL OR f.first_full >= t.m0 THEN 0
                      ELSE ((extract(year FROM t.m0) - extract(year FROM f.first_full)) * 12
                            + extract(month FROM t.m0) - extract(month FROM f.first_full))::integer END AS covered
          FROM f, t)
    SELECT c.covered >= 6, least(c.covered, 6), greatest(6 - c.covered, 0) FROM c;
$$;

-- Every predicted cost in the next p_horizon_days, including those a known bill or cash flow
-- already covers (covered_by is then that item's label). Rules:
--   monthly        spend in all 6 history months: once a month on the usual day, min..max of the months
--   every_months   at least 2 months with spend, always k (2..5) months apart, none missed:
--                  every k months on the usual day, min..max of those months
--   one_off        anything else: 0..max, counted once, tomorrow
-- A cost already paid within half a rhythm before its date is dropped. One whose date passed
-- unpaid moves to tomorrow (late) if it is less than half a rhythm late, else it is skipped.
-- Each known item (open payable invoice or outgoing cash flow with a category) covers the nearest
-- uncovered cost in its category within half that cost's rhythm (one-offs: anywhere).
CREATE FUNCTION estimate_costs(p_horizon_days integer DEFAULT 90)
RETURNS TABLE (category text, rhythm text, every_months integer, on_date date, day integer,
               low_cents bigint, high_cents bigint, late boolean, covered_by text)
LANGUAGE plpgsql STABLE
SET jit = off
AS $$
DECLARE
    v_d0       date := kerdos_today();
    v_reach    date := kerdos_today() + p_horizon_days + 75; -- costs and known items just past the horizon still pair up
    v_cat      text[];
    v_rhythm   text[];
    v_k        integer[];
    v_date     date[];
    v_low      bigint[];
    v_high     bigint[];
    v_late     boolean[];
    v_half     integer[];
    v_cover    text[];
    v_best     integer;
    v_best_gap integer;
    k          record;
    i          integer;
BEGIN
    IF NOT (SELECT s.ready FROM estimate_status() s) THEN
        RETURN;
    END IF;

    WITH t AS (SELECT v_d0 AS d0, date_trunc('month', v_d0)::date AS m0),
    tx AS (SELECT CASE WHEN bt.category = ANY (kerdos_spend_categories()) THEN bt.category ELSE 'Other' END AS cat,
                  bt.booked_date, -bt.amount_cents AS amt
           FROM bank_transactions bt JOIN bank_accounts a ON a.id = bt.bank_account_id AND a.is_primary
           WHERE bt.amount_cents < 0),
    hist AS (SELECT tx.cat, tx.amt, extract(day FROM tx.booked_date)::integer AS dd,
                    ((extract(year FROM tx.booked_date) - extract(year FROM t.m0)) * 12
                     + extract(month FROM tx.booked_date) - extract(month FROM t.m0))::integer AS mo
             FROM tx, t
             WHERE tx.booked_date >= (t.m0 - interval '6 months')::date AND tx.booked_date < t.m0),
    months AS (SELECT hist.cat, hist.mo, sum(hist.amt)::bigint AS total FROM hist GROUP BY hist.cat, hist.mo),
    gaps AS (SELECT g.cat, array_agg(DISTINCT g.gap) AS gs
             FROM (SELECT months.cat, months.mo - lag(months.mo) OVER (PARTITION BY months.cat ORDER BY months.mo) AS gap
                   FROM months) g
             WHERE g.gap IS NOT NULL GROUP BY g.cat),
    cats AS (SELECT m.cat, count(*)::integer AS n, max(m.mo) AS last_mo, min(m.total) AS min_t, max(m.total) AS max_t,
                    (SELECT percentile_disc(0.5) WITHIN GROUP (ORDER BY h.dd) FROM hist h WHERE h.cat = m.cat) AS med
             FROM months m GROUP BY m.cat),
    cls AS (SELECT c.*, CASE WHEN c.n = 6 THEN 1
                             WHEN c.n >= 2 AND cardinality(g.gs) = 1 AND g.gs[1] BETWEEN 2 AND 5
                                  AND c.last_mo + g.gs[1] >= 0 THEN g.gs[1] END AS k
            FROM cats c LEFT JOIN gaps g ON g.cat = c.cat),
    rhythmic AS (
        SELECT cls.cat, CASE cls.k WHEN 1 THEN 'monthly' ELSE 'every_months' END AS rhythm, cls.k,
               (ms.month_start + (least(cls.med, extract(day FROM ms.month_start + interval '1 month' - interval '1 day')::integer) - 1))::date AS due,
               cls.min_t AS low, cls.max_t AS high, 15 * cls.k AS half
        FROM cls CROSS JOIN t
        CROSS JOIN LATERAL generate_series(cls.last_mo + cls.k, cls.last_mo + cls.k + 60, cls.k) AS g(mo)
        CROSS JOIN LATERAL (SELECT (t.m0 + make_interval(months => g.mo))::date AS month_start) ms
        WHERE cls.k IS NOT NULL AND ms.month_start <= v_reach),
    placed AS (
        SELECT r.*,
               EXISTS (SELECT 1 FROM tx WHERE tx.cat = r.cat AND tx.booked_date BETWEEN r.due - r.half AND v_d0) AS paid
        FROM rhythmic r),
    costs AS (
        SELECT p.cat, p.rhythm, p.k, CASE WHEN p.due <= v_d0 THEN v_d0 + 1 ELSE p.due END AS on_date,
               p.low, p.high, p.due <= v_d0 AS late, p.half
        FROM placed p
        WHERE NOT p.paid AND (p.due > v_d0 OR v_d0 - p.due < p.half)
        UNION ALL
        SELECT cls.cat, 'one_off', NULL, v_d0 + 1, 0, cls.max_t, false, NULL
        FROM cls WHERE cls.k IS NULL)
    SELECT array_agg(c.cat ORDER BY c.on_date, c.cat), array_agg(c.rhythm ORDER BY c.on_date, c.cat),
           array_agg(c.k ORDER BY c.on_date, c.cat), array_agg(c.on_date ORDER BY c.on_date, c.cat),
           array_agg(c.low ORDER BY c.on_date, c.cat), array_agg(c.high ORDER BY c.on_date, c.cat),
           array_agg(c.late ORDER BY c.on_date, c.cat), array_agg(c.half ORDER BY c.on_date, c.cat)
    INTO v_cat, v_rhythm, v_k, v_date, v_low, v_high, v_late, v_half
    FROM costs c;

    IF v_cat IS NULL THEN
        RETURN;
    END IF;
    v_cover := array_fill(NULL::text, ARRAY[cardinality(v_cat)]);

    -- Known items, earliest first, each covering at most one predicted cost.
    FOR k IN
        SELECT ki.cat, ki.on_date, ki.label FROM (
            SELECT i.category AS cat, greatest(o.due_date, v_d0 + 1) AS on_date,
                   o.counterparty_name || ' · ' || coalesce(o.description, o.number) AS label
            FROM invoice_overview o JOIN invoices i ON i.id = o.id
            WHERE o.direction = 'payable' AND o.status = 'sent' AND o.outstanding_cents > 0 AND i.category IS NOT NULL
            UNION ALL
            SELECT c.category, occ::date, c.label
            FROM cashflows c
            CROSS JOIN LATERAL generate_series(
                c.next_date::timestamp, least(coalesce(c.end_date, v_reach), v_reach)::timestamp,
                CASE c.recurrence WHEN 'weekly' THEN interval '1 week' WHEN 'monthly' THEN interval '1 month'
                                  WHEN 'yearly' THEN interval '1 year' ELSE interval '100 years' END) AS occ
            WHERE c.active AND c.direction = 'out' AND c.category = ANY (kerdos_spend_categories()) AND occ::date >= v_d0
        ) ki
        WHERE ki.on_date <= v_reach
        ORDER BY ki.on_date, ki.label
    LOOP
        v_best := NULL;
        FOR i IN 1 .. cardinality(v_cat) LOOP
            CONTINUE WHEN v_cover[i] IS NOT NULL OR v_cat[i] <> k.cat;
            CONTINUE WHEN v_half[i] IS NOT NULL AND abs(v_date[i] - k.on_date) > v_half[i];
            CONTINUE WHEN v_half[i] IS NULL AND k.on_date > v_d0 + p_horizon_days;
            IF v_best IS NULL OR abs(v_date[i] - k.on_date) < v_best_gap THEN
                v_best := i;
                v_best_gap := abs(v_date[i] - k.on_date);
            END IF;
        END LOOP;
        IF v_best IS NOT NULL THEN
            v_cover[v_best] := k.label;
        END IF;
    END LOOP;

    FOR i IN 1 .. cardinality(v_cat) LOOP
        CONTINUE WHEN v_date[i] > v_d0 + p_horizon_days;
        category := v_cat[i]; rhythm := v_rhythm[i]; every_months := v_k[i]; on_date := v_date[i];
        day := v_date[i] - v_d0; low_cents := v_low[i]; high_cents := v_high[i]; late := v_late[i];
        covered_by := v_cover[i];
        RETURN NEXT;
    END LOOP;
END;
$$;

-- The estimated balance range per day: the hard forecast plus every uncovered predicted cost,
-- at its highest amount (low_cents) and at its lowest (high_cents). No rows until ready.
CREATE FUNCTION estimate_band(p_horizon_days integer DEFAULT 90)
RETURNS TABLE (day integer, on_date date, low_cents bigint, high_cents bigint)
LANGUAGE sql STABLE
SET jit = off
AS $$
    WITH c AS (SELECT e.day, sum(e.high_cents) AS hi, sum(e.low_cents) AS lo
               FROM estimate_costs(p_horizon_days) e WHERE e.covered_by IS NULL GROUP BY e.day)
    SELECT p.day, p.on_date,
           (p.balance_cents - sum(coalesce(c.hi, 0)) OVER (ORDER BY p.day))::bigint,
           (p.balance_cents - sum(coalesce(c.lo, 0)) OVER (ORDER BY p.day))::bigint
    FROM forecast_points(p_horizon_days) p
    LEFT JOIN c ON c.day = p.day
    WHERE (SELECT s.ready FROM estimate_status() s)
    ORDER BY p.day;
$$;

COMMIT;
