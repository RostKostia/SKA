import type { Metadata } from "next";
import { Suspense } from "react";
import { saveMyReminders } from "@/app/(app)/actions";
import { apiErrorView } from "@/components/ErrorPanel";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { TemplateEditor } from "@/components/reminders/TemplateEditor";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardHeader, CardTitle } from "@/components/ui/Card";
import { Input } from "@/components/ui/Input";
import { Table, TBody, Td, Th, THead, Tr } from "@/components/ui/Table";
import { getApi } from "@/lib/api";
import { formatDate } from "@/lib/format";
import { formatDays } from "@/lib/reminders";
import type { Tone } from "@/lib/status";

export const metadata: Metadata = { title: "Reminders · Kerdos" };

// Behind the session-reading shell, so this page blocks on the server instead of prerendering instantly.
export const instant = false;

const step = (i: number) => ({ "--i": i }) as React.CSSProperties;

function emailTone(status: string): Tone {
  if (status === "sent") return "success";
  if (status === "failed") return "danger";
  return "neutral";
}

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <label className="grid gap-1 text-sm font-medium">
      {label}
      {children}
      {hint ? <span className="text-xs font-normal text-muted">{hint}</span> : null}
    </label>
  );
}

async function RemindersPageContent() {
  const api = getApi();
  let data;
  try {
    data = await Promise.all([api.getMyReminders(), api.listMessages()]);
  } catch (error) {
    return apiErrorView(error);
  }
  const [mine, messages] = data;
  const s = mine.settings;

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title="Reminders"
        description="Kerdos reminds clients by email for the invoices you created. These are your settings; change one invoice on the Invoices page."
      />

      <Card aria-labelledby="schedule-title" className="reveal" style={step(1)}>
        <CardHeader>
          <CardTitle id="schedule-title">Your schedule</CardTitle>
          <Badge tone={s.enabled ? "success" : "neutral"}>{s.enabled ? "On" : "Off"}</Badge>
        </CardHeader>
        <form action={saveMyReminders} className="grid gap-4">
          <input type="hidden" name="returnTo" value="/reminders" />
          <label className="flex items-center gap-2 text-sm font-medium">
            <input type="checkbox" name="enabled" defaultChecked={s.enabled} className="size-4 accent-[var(--accent)]" />
            Send reminders automatically
          </label>
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Field label="Days before the due date" hint="For example 7, 1. Leave empty for none.">
              <Input name="before_due_days" defaultValue={formatDays(s.before_due_days)} placeholder="7, 1" />
            </Field>
            <Field label="First one after the due date (days)">
              <Input name="first_after_due_days" inputMode="numeric" defaultValue={s.first_after_due_days} />
            </Field>
            <Field label="Then every (days)">
              <Input name="every_days" inputMode="numeric" defaultValue={s.every_days} />
            </Field>
            <Field label="At most (reminders)" hint="Overdue reminders per invoice.">
              <Input name="max_reminders" inputMode="numeric" defaultValue={s.max_reminders} />
            </Field>
            <Field label="Your timezone" hint="Like Asia/Nicosia.">
              <Input name="timezone" defaultValue={s.timezone} />
            </Field>
            <div className="grid grid-cols-2 gap-3">
              <Field label="Quiet from">
                <Input name="quiet_from" type="time" defaultValue={s.quiet_from} />
              </Field>
              <Field label="Until">
                <Input name="quiet_to" type="time" defaultValue={s.quiet_to} />
              </Field>
            </div>
          </div>
          <label className="flex items-center gap-2 text-sm font-medium">
            <input type="checkbox" name="on_due_date" defaultChecked={s.on_due_date} className="size-4 accent-[var(--accent)]" />
            Also remind on the due date
          </label>
          <p className="text-sm text-muted">
            Nothing is sent automatically during the quiet hours; it waits for the morning. Reminders stop as soon as an invoice is paid or voided, and a client can opt out from the link in every email.
          </p>
          <div>
            <Button type="submit" variant="primary">Save schedule</Button>
          </div>
        </form>
      </Card>

      <section aria-labelledby="wording-title" className="reveal grid gap-4" style={step(2)}>
        <div className="grid gap-1">
          <h2 id="wording-title" className="text-base font-semibold">Your wording</h2>
          <p className="text-sm text-muted">Edit the subject and message of each reminder. Changing them affects only your invoices.</p>
        </div>
        <div className="grid gap-4 xl:grid-cols-2">
          {mine.templates.map((wording) => (
            <TemplateEditor key={`${wording.kind}-${wording.tone}-${wording.custom}`} wording={wording} placeholders={mine.placeholders} />
          ))}
        </div>
      </section>

      <section aria-labelledby="log-title" className="reveal grid gap-3" style={step(3)}>
        <h2 id="log-title" className="text-base font-semibold">Emails sent</h2>
        {messages.length === 0 ? (
          <Card>
            <p className="text-muted">Nothing sent yet.</p>
          </Card>
        ) : (
          <Table caption="Emails sent by Kerdos">
            <THead>
              <Tr>
                <Th>Date</Th>
                <Th>To</Th>
                <Th>Subject</Th>
                <Th>Type</Th>
                <Th>How</Th>
                <Th>Status</Th>
              </Tr>
            </THead>
            <TBody>
              {messages.map((m) => (
                <Tr key={m.id}>
                  <Td className="whitespace-nowrap">{formatDate(m.business_date)}</Td>
                  <Td><span className="block max-w-48 truncate" title={m.recipient}>{m.recipient}</span></Td>
                  <Th scope="row" className="text-left font-medium normal-case tracking-normal text-foreground">
                    <span className="block max-w-64 truncate" title={m.subject}>{m.subject}</span>
                  </Th>
                  <Td className="whitespace-nowrap">{m.kind}{m.tone ? `, ${m.tone}` : ""}</Td>
                  <Td className="whitespace-nowrap">{m.mode === "automated" ? "Automatic" : "By you"}</Td>
                  <Td>
                    <Badge tone={emailTone(m.status)}>{m.status}</Badge>
                    {m.error ? <span className="ml-2 text-sm text-danger">{m.error}</span> : null}
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        )}
      </section>
    </div>
  );
}

export default function RemindersPage() {
  return (
    <Suspense fallback={<PageFallback />}>
      <RemindersPageContent />
    </Suspense>
  );
}
