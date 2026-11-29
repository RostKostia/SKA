-- Reminder emails in a professional tone and a fixed shape: greeting, why the email was sent, the
-- invoice details, then what to do. Kerdos adds the pay link, the sign-off and the opt-out line.
-- Only templates that still carry the original wording are replaced: anything a user edited stays.

BEGIN;

UPDATE message_templates SET
    subject = 'Payment reminder: invoice {invoice_number} due on {due_date}',
    body = 'Dear {client_name},

This is a courtesy reminder that invoice {invoice_number} is due for payment on {due_date}.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}

If you have already arranged payment, please disregard this message.'
WHERE kind = 'upcoming' AND tone IS NULL AND language = 'en'
  AND body = 'Hi {client_name}, a friendly reminder that invoice {invoice_number} for {amount} is due on {due_date}. {payment_link}';

UPDATE message_templates SET
    subject = 'Payment reminder: invoice {invoice_number} is overdue',
    body = 'Dear {client_name},

Our records show that invoice {invoice_number} has not yet been paid and is now past its due date.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}
Days overdue: {days_overdue}

If you have already made this payment, thank you, and please disregard this message. Otherwise, we would be grateful if you could arrange payment at your earliest convenience.'
WHERE kind = 'overdue' AND tone = 'polite' AND language = 'en'
  AND body = 'Hi {client_name}, a friendly reminder that invoice {invoice_number} for {amount} is still open. You can pay in one tap: {payment_link}';

UPDATE message_templates SET
    subject = 'Overdue invoice {invoice_number}: payment required',
    body = 'Dear {client_name},

Invoice {invoice_number} remains unpaid despite our earlier reminder. Please arrange payment in full today, or reply to this email to let us know when we can expect it.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}
Days overdue: {days_overdue}

If there is a problem with the invoice, please tell us so that we can resolve it.'
WHERE kind = 'overdue' AND tone = 'firm' AND language = 'en'
  AND body = 'Hi {client_name}, invoice {invoice_number} ({amount}) is now {days_overdue} days overdue. Please pay it today: {payment_link}';

UPDATE message_templates SET
    subject = 'Final notice: invoice {invoice_number}',
    body = 'Dear {client_name},

This is our final reminder about invoice {invoice_number}, which remains unpaid after repeated reminders. Please settle the amount due today.

Invoice: {invoice_number}
Amount due: {amount}
Due date: {due_date}
Days overdue: {days_overdue}

If you are unable to pay in full, reply to this email today so that we can agree a payment plan. If we do not hear from you, we will have to consider further steps to recover the amount.'
WHERE kind = 'overdue' AND tone = 'final' AND language = 'en'
  AND body = 'Final notice: invoice {invoice_number} ({amount}) is {days_overdue} days overdue. Please pay today, or reply to agree a plan. {payment_link}';

COMMIT;
