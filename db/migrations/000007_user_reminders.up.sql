-- Reminders per user. Each user sets how and when reminders go out for the invoices they created, and
-- can edit the wording. A single invoice can override both. Without any of this a user gets the
-- company's reminder policy and templates, exactly as before.

-- Whose invoice it is. Invoices that existed before belong to the owner.
ALTER TABLE invoices ADD COLUMN created_by uuid REFERENCES users (id) ON DELETE SET NULL;
UPDATE invoices SET created_by = (SELECT id FROM users WHERE role = 'admin' ORDER BY created_at LIMIT 1);

CREATE TABLE user_reminder_settings (
    user_id              uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    enabled              boolean     NOT NULL DEFAULT true,
    before_due_days      integer[]   NOT NULL DEFAULT '{7,1}' CHECK (0 < ALL (before_due_days)),
    on_due_date          boolean     NOT NULL DEFAULT true,
    first_after_due_days integer     NOT NULL DEFAULT 3 CHECK (first_after_due_days >= 0),
    every_days           integer     NOT NULL DEFAULT 3 CHECK (every_days > 0),
    max_reminders        integer     NOT NULL DEFAULT 5 CHECK (max_reminders > 0),
    timezone             text        NOT NULL DEFAULT 'Asia/Nicosia',
    quiet_from           time        NOT NULL DEFAULT '21:00', -- no automatic reminders between quiet_from and quiet_to, local time
    quiet_to             time        NOT NULL DEFAULT '08:00',
    updated_at           timestamptz NOT NULL DEFAULT now()
);

-- The user's own wording for one kind of reminder: before the due date, or overdue at a tone.
CREATE TABLE user_reminder_templates (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind       text        NOT NULL CHECK (kind IN ('upcoming', 'overdue')),
    tone       text        NOT NULL DEFAULT '' CHECK (tone IN ('', 'polite', 'firm', 'final')),
    subject    text        NOT NULL CHECK (length(subject) BETWEEN 1 AND 200),
    body       text        NOT NULL CHECK (length(body) BETWEEN 1 AND 5000),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, kind, tone),
    CHECK ((kind = 'overdue') = (tone <> ''))
);

-- One invoice's own schedule and wording. A NULL column means "use the user's setting".
CREATE TABLE invoice_reminder_overrides (
    invoice_id           uuid PRIMARY KEY REFERENCES invoices (id) ON DELETE CASCADE,
    enabled              boolean,
    before_due_days      integer[]   CHECK (0 < ALL (before_due_days)),
    on_due_date          boolean,
    first_after_due_days integer     CHECK (first_after_due_days >= 0),
    every_days           integer     CHECK (every_days > 0),
    max_reminders        integer     CHECK (max_reminders > 0),
    subject              text        CHECK (length(subject) BETWEEN 1 AND 200),
    body                 text        CHECK (length(body) BETWEEN 1 AND 5000),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CHECK ((subject IS NULL) = (body IS NULL))
);

-- Every reminder email carries a link to opt out. Opting out stops reminders to that client.
ALTER TABLE counterparties
    ADD COLUMN optout_token           text UNIQUE DEFAULT encode(gen_random_bytes(16), 'hex'),
    ADD COLUMN reminders_opted_out_at timestamptz;

-- What is due now: the invoice's override, else its creator's settings, else the company policy.
-- On the due date itself the "on the due date" reminder goes out.
CREATE OR REPLACE VIEW reminders_due AS
WITH base AS (
    SELECT o.id AS invoice_id, o.number, o.counterparty_id, o.due_date, o.outstanding_cents,
           rp.id AS policy_id,
           coalesce(ov.before_due_days, us.before_due_days, rp.before_due_days)              AS before_due_days,
           coalesce(ov.on_due_date, us.on_due_date, false)                                    AS on_due_date,
           coalesce(ov.first_after_due_days, us.first_after_due_days, rp.first_after_due_days) AS first_after_due_days,
           coalesce(ov.every_days, us.every_days, rp.every_days)                              AS every_days,
           rp.tone_steps,
           coalesce(ov.max_reminders, us.max_reminders, rp.max_reminders)                     AS max_reminders,
           inv.created_by AS owner_id
    FROM invoice_overview o
    JOIN invoices inv ON inv.id = o.id
    JOIN counterparties c ON c.id = o.counterparty_id
    JOIN reminder_policies rp ON rp.id = coalesce(c.reminder_policy_id, (SELECT id FROM reminder_policies WHERE is_default))
    LEFT JOIN invoice_reminder_overrides ov ON ov.invoice_id = o.id
    LEFT JOIN user_reminder_settings us ON us.user_id = inv.created_by
    WHERE o.direction = 'receivable' AND o.status = 'sent' AND NOT o.is_financed
      AND o.outstanding_cents > 0 AND coalesce(ov.enabled, us.enabled, rp.enabled)
      AND c.reminders_opted_out_at IS NULL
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
       'invoice:' || invoice_id || ':overdue:' || next_sequence AS dedupe_key, owner_id
FROM overdue
WHERE due_on <= kerdos_today()
  AND (max_reminders IS NULL OR next_sequence <= max_reminders)
UNION ALL
SELECT 'upcoming', b.invoice_id, b.number, b.policy_id, NULL, NULL, b.due_date - d.days, b.outstanding_cents,
       'invoice:' || b.invoice_id || ':upcoming:' || d.days, b.owner_id
FROM base b
CROSS JOIN LATERAL unnest(CASE WHEN b.on_due_date THEN array_append(b.before_due_days, 0) ELSE b.before_due_days END) AS d(days)
WHERE b.due_date - d.days <= kerdos_today() AND kerdos_today() <= b.due_date
  AND NOT EXISTS (SELECT 1 FROM outbound_messages m
                  WHERE m.dedupe_key = 'invoice:' || b.invoice_id || ':upcoming:' || d.days);
