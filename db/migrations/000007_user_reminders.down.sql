-- Back to the company-wide rules.
DROP VIEW reminders_due;
CREATE VIEW reminders_due AS
WITH base AS (
    SELECT o.id AS invoice_id, o.number, o.counterparty_id, o.due_date, o.outstanding_cents,
           rp.id AS policy_id, rp.before_due_days, rp.first_after_due_days, rp.every_days,
           rp.tone_steps, rp.max_reminders
    FROM invoice_overview o
    JOIN counterparties c ON c.id = o.counterparty_id
    JOIN reminder_policies rp ON rp.id = coalesce(c.reminder_policy_id, (SELECT id FROM reminder_policies WHERE is_default))
    WHERE o.direction = 'receivable' AND o.status = 'sent' AND NOT o.is_financed
      AND o.outstanding_cents > 0 AND rp.enabled
),
overdue AS (
    SELECT b.*,
           coalesce(s.sent_count, 0) + 1 AS next_sequence,
           CASE WHEN s.last_date IS NULL THEN b.due_date + b.first_after_due_days
                ELSE s.last_date + b.every_days END AS due_on
    FROM base b
    LEFT JOIN LATERAL (
        SELECT count(*) AS sent_count, max(business_date) AS last_date
        FROM outbound_messages m
        WHERE m.invoice_id = b.invoice_id AND m.kind = 'overdue' AND m.status IN ('queued', 'sent')
    ) s ON true
)
SELECT 'overdue'::text AS kind, invoice_id, number, policy_id, next_sequence AS sequence,
       tone_steps[least(next_sequence, cardinality(tone_steps))] AS tone, due_on, outstanding_cents,
       'invoice:' || invoice_id || ':overdue:' || next_sequence AS dedupe_key
FROM overdue
WHERE due_on <= kerdos_today()
  AND (max_reminders IS NULL OR next_sequence <= max_reminders)
UNION ALL
SELECT 'upcoming', b.invoice_id, b.number, b.policy_id, NULL, NULL, b.due_date - d.days, b.outstanding_cents,
       'invoice:' || b.invoice_id || ':upcoming:' || d.days
FROM base b
CROSS JOIN LATERAL unnest(b.before_due_days) AS d(days)
WHERE b.due_date - d.days <= kerdos_today() AND kerdos_today() < b.due_date
  AND NOT EXISTS (SELECT 1 FROM outbound_messages m
                  WHERE m.dedupe_key = 'invoice:' || b.invoice_id || ':upcoming:' || d.days);

ALTER TABLE counterparties DROP COLUMN reminders_opted_out_at, DROP COLUMN optout_token;
DROP TABLE invoice_reminder_overrides;
DROP TABLE user_reminder_templates;
DROP TABLE user_reminder_settings;
ALTER TABLE invoices DROP COLUMN created_by;
