-- Puts the original wording back on the templates that still carry the new one.

BEGIN;

UPDATE message_templates SET
    subject = 'Invoice {invoice_number} is due on {due_date}',
    body = 'Hi {client_name}, a friendly reminder that invoice {invoice_number} for {amount} is due on {due_date}. {payment_link}'
WHERE kind = 'upcoming' AND tone IS NULL AND language = 'en' AND subject = 'Payment reminder: invoice {invoice_number} due on {due_date}';

UPDATE message_templates SET
    subject = 'Reminder: invoice {invoice_number}',
    body = 'Hi {client_name}, a friendly reminder that invoice {invoice_number} for {amount} is still open. You can pay in one tap: {payment_link}'
WHERE kind = 'overdue' AND tone = 'polite' AND language = 'en' AND subject = 'Payment reminder: invoice {invoice_number} is overdue';

UPDATE message_templates SET
    subject = 'Invoice {invoice_number} is {days_overdue} days overdue',
    body = 'Hi {client_name}, invoice {invoice_number} ({amount}) is now {days_overdue} days overdue. Please pay it today: {payment_link}'
WHERE kind = 'overdue' AND tone = 'firm' AND language = 'en' AND subject = 'Overdue invoice {invoice_number}: payment required';

UPDATE message_templates SET
    subject = 'Final notice: invoice {invoice_number}',
    body = 'Final notice: invoice {invoice_number} ({amount}) is {days_overdue} days overdue. Please pay today, or reply to agree a plan. {payment_link}'
WHERE kind = 'overdue' AND tone = 'final' AND language = 'en' AND body LIKE 'Dear {client_name},%final reminder about invoice%';

COMMIT;
