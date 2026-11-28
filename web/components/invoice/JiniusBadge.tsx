import { Badge } from "@/components/ui/Badge";
import type { Invoice } from "@/lib/api/types";
import type { Tone } from "@/lib/status";

const STATUS: Record<string, { label: string; tone: Tone; hint: string }> = {
  WaitingApproval: { label: "Jinius: waiting", tone: "warning", hint: "Issued on Jinius. The client has not approved it yet." },
  WaitingForApproval: { label: "Jinius: waiting", tone: "warning", hint: "Issued on Jinius. The client has not approved it yet." },
  InReview: { label: "Jinius: in review", tone: "info", hint: "Jinius is reviewing this invoice." },
  Approved: { label: "Jinius: approved", tone: "success", hint: "The client approved it on Jinius." },
  Paid: { label: "Jinius: paid", tone: "success", hint: "Jinius reports it as paid." },
  Rejected: { label: "Jinius: rejected", tone: "danger", hint: "The client rejected it on Jinius." },
  Voided: { label: "Jinius: voided", tone: "neutral", hint: "This invoice was voided on Jinius." },
  email_only: { label: "Email only", tone: "neutral", hint: "The client isn't on Jinius, so the invoice went by email." },
};

// Where an invoice stands on Jinius. Nothing is shown before it was sent.
export function JiniusBadge({ invoice }: { invoice: Pick<Invoice, "jinius_status" | "jinius_error"> & { status?: string } }) {
  if (invoice.jinius_error && invoice.jinius_status !== "email_only") {
    return <Badge tone="danger" title={invoice.jinius_error}>Jinius: failed</Badge>;
  }
  if (!invoice.jinius_status) return null;
  // Paid in Kerdos (a mock payment, for now): a "waiting" Jinius status is out of date, so hide it.
  if (invoice.status === "paid" && ["WaitingApproval", "WaitingForApproval", "Approved", "InReview"].includes(invoice.jinius_status)) return null;
  const known = STATUS[invoice.jinius_status];
  const title = invoice.jinius_error ? `${known?.hint ?? ""} ${invoice.jinius_error}`.trim() : known?.hint;
  return (
    <Badge tone={known?.tone ?? "neutral"} title={title}>
      {known?.label ?? `Jinius: ${invoice.jinius_status}`}
    </Badge>
  );
}
