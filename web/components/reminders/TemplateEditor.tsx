"use client";

import { useEffect, useState } from "react";
import { previewReminder, resetTemplate, saveTemplate, sendTestReminder } from "@/app/(app)/actions";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardHeader, CardTitle } from "@/components/ui/Card";
import { Input } from "@/components/ui/Input";
import { Textarea } from "@/components/ui/Textarea";
import type { ReminderPreview, ReminderWording } from "@/lib/api/types";

type Shown = { preview: ReminderPreview } | { error: string } | null;

// One reminder's wording: edit, see it filled in with sample values as you type, send yourself a
// test, save or go back to the standard text. The preview is shown as plain text, so it is escaped.
export function TemplateEditor({ wording, placeholders }: { wording: ReminderWording; placeholders: string[] }) {
  const [subject, setSubject] = useState(wording.subject);
  const [body, setBody] = useState(wording.body);
  const [shown, setShown] = useState<Shown>(null);
  const [testing, setTesting] = useState<string | null>(null);

  useEffect(() => {
    let current = true;
    const timer = setTimeout(async () => {
      const result = await previewReminder(subject, body);
      if (current) setShown("error" in result ? { error: result.error } : { preview: result });
    }, 300);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [subject, body]);

  async function test() {
    setTesting("Sending…");
    const result = await sendTestReminder(subject, body);
    setTesting("error" in result ? result.error : "Sent to your email.");
  }

  const preview = shown && "preview" in shown ? shown.preview : null;
  return (
    <Card aria-label={wording.label}>
      <CardHeader>
        <CardTitle>{wording.label}</CardTitle>
        <Badge tone={wording.custom ? "info" : "neutral"}>{wording.custom ? "Your wording" : "Standard"}</Badge>
      </CardHeader>
      <form action={saveTemplate} className="grid gap-4">
        <input type="hidden" name="kind" value={wording.kind} />
        <input type="hidden" name="tone" value={wording.tone} />
        <input type="hidden" name="returnTo" value="/reminders" />
        <label className="grid gap-1 text-sm font-medium">
          Subject
          <Input name="subject" value={subject} onChange={(e) => setSubject(e.target.value)} maxLength={200} required />
        </label>
        <label className="grid gap-1 text-sm font-medium">
          Message
          <Textarea name="body" value={body} onChange={(e) => setBody(e.target.value)} maxLength={5000} rows={7} required />
        </label>
        <p className="text-xs text-muted">
          You can use {placeholders.map((p) => `{{${p}}}`).join(", ")}. The payment link and an opt-out link are added to every email.
        </p>

        <div className="grid gap-2 rounded-md border border-border bg-background p-3" aria-live="polite">
          <p className="text-xs font-medium uppercase tracking-wide text-muted">Preview with sample values</p>
          {shown && "error" in shown ? <p className="text-sm text-danger">{shown.error}</p> : null}
          {preview ? (
            <>
              <p className="break-words font-medium [overflow-wrap:anywhere]">{preview.subject}</p>
              <p className="whitespace-pre-line text-sm text-muted [overflow-wrap:anywhere]">{preview.body}</p>
              {preview.unknown_placeholders.length > 0 ? (
                <p className="text-sm text-danger">
                  Unknown placeholder {preview.unknown_placeholders.map((p) => `{{${p}}}`).join(", ")}: it cannot be saved.
                </p>
              ) : null}
            </>
          ) : null}
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <Button type="submit" variant="primary">Save</Button>
          <Button type="button" onClick={test}>Send test to me</Button>
          {wording.custom ? (
            <Button type="submit" formAction={resetTemplate} formNoValidate>Use the standard wording</Button>
          ) : null}
          {testing ? <span role="status" className="text-sm text-muted">{testing}</span> : null}
        </div>
      </form>
    </Card>
  );
}
