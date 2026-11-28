"use client";

import { resetInvoiceReminder, saveInvoiceReminder } from "@/app/(app)/actions";
import { Button } from "@/components/ui/Button";
import { Dialog, DialogContent, DialogTrigger } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { Textarea } from "@/components/ui/Textarea";
import type { ReminderRow } from "@/lib/api/types";
import { ReminderFields } from "./ReminderFields";

// A small editor for one invoice: its own schedule and wording, or back to the owner's settings.
export function ReminderEditor({ row, number, returnTo }: { row: ReminderRow; number: string; returnTo: string }) {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button size="sm" aria-label={`Edit reminders for ${number}`}>Edit</Button>
      </DialogTrigger>
      <DialogContent title={`Reminders for ${number}`} description="Only this invoice changes. Leave a field blank to use your own setting." className="max-h-[90vh] w-[min(44rem,calc(100vw-2rem))] overflow-y-auto">
        <form action={saveInvoiceReminder} className="grid gap-4">
          <input type="hidden" name="id" value={row.invoice_id} />
          <input type="hidden" name="returnTo" value={returnTo} />
          <ReminderFields defaults={row} />
          <label className="grid gap-1 text-sm font-medium">
            Subject (optional)
            <Input name="subject" defaultValue={row.subject ?? ""} maxLength={200} placeholder="Reminder: invoice {{invoiceNumber}}" />
          </label>
          <label className="grid gap-1 text-sm font-medium">
            Message (needed with a subject)
            <Textarea name="body" defaultValue={row.body ?? ""} maxLength={5000} rows={5} placeholder="Hi {{customerName}}, ..." />
          </label>
          <div className="flex flex-wrap gap-3">
            <Button type="submit" variant="primary">Save</Button>
            {row.source === "invoice" ? <Button type="submit" formAction={resetInvoiceReminder} formNoValidate>Use my settings</Button> : null}
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
