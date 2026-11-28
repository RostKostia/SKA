import { acceptOffer, sendCampaignChat } from "@/app/(app)/actions";
import { apiErrorView } from "@/components/ErrorPanel";
import { ScrollToEnd } from "@/components/ScrollToEnd";
import { StatusBadge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { getApi } from "@/lib/api";
import type { ChatMessage, Invoice } from "@/lib/api/types";
import { formatDate, formatMoney, formatMoneyCompact } from "@/lib/format";
import { cn } from "@/lib/utils";

const EXAMPLES = ["Remind now", "Will I go negative?", "Show outstanding receivables"];

type Where = { campaignId: string; returnTo: string };

function SendKey({ text, variant, where }: { text: string; variant?: "primary"; where: Where }) {
  return (
    <form action={sendCampaignChat}>
      <input type="hidden" name="campaignId" value={where.campaignId} />
      <input type="hidden" name="text" value={text} />
      <input type="hidden" name="returnTo" value={where.returnTo} />
      <Button type="submit" variant={variant} size="sm">{text}</Button>
    </form>
  );
}

function InvoiceCard({ invoice }: { invoice: Invoice }) {
  return (
    <div className="grid gap-1 rounded-md border border-border bg-background p-3">
      <div className="flex items-center justify-between gap-3">
        <h3 className="text-sm font-semibold">{invoice.number}</h3>
        <StatusBadge status={invoice.display_status} compact />
      </div>
      <p className="break-words text-sm">{invoice.counterparty_name}</p>
      <p className="tabular text-xl font-semibold">{formatMoney(invoice.amount_cents, invoice.currency)}</p>
      <p className="text-sm text-muted">Due {formatDate(invoice.due_date)}</p>
    </div>
  );
}

// What the backend asks the UI to draw under a message.
function MessageCard({ message, where }: { message: ChatMessage; where: Where }) {
  const card = message.card;
  if (message.invoice) return <InvoiceCard invoice={message.invoice} />;
  if (!card) return null;
  if (card.type === "warning" && card.shortfall_cents) {
    return <SendKey text={`Get ${formatMoneyCompact(card.shortfall_cents, "EUR")} now`} variant="primary" where={where} />;
  }
  if (card.type === "offer" && card.offer_id) {
    return (
      <form action={acceptOffer}>
        <input type="hidden" name="id" value={card.offer_id} />
        <input type="hidden" name="returnTo" value={where.returnTo} />
        <Button type="submit" variant="primary" size="sm">Accept {formatMoneyCompact(card.amount_cents ?? 0, "EUR")}</Button>
      </form>
    );
  }
  if (card.type === "suggestions" && card.chips?.length) {
    return <div className="flex flex-wrap gap-2">{card.chips.map((chip) => <SendKey key={chip} text={chip} where={where} />)}</div>;
  }
  return null;
}

// One campaign's chat: its messages, a few things to try and the box to type in. Each campaign has a
// chat of its own, so this shows only what was said about this invoice. returnTo is the page to come
// back to after sending, so the same component works in the invoices side panel and on its own page.
export async function CampaignChat({ campaignId, returnTo }: Where) {
  let messages;
  try {
    messages = await getApi().listCampaignChat(campaignId);
  } catch (error) {
    return apiErrorView(error);
  }
  const where = { campaignId, returnTo };

  return (
    <div className="grid gap-4">
      {messages.length > 0 ? (
        <ol className="grid list-none gap-3 p-0" aria-label="Conversation">
          {messages.map((m) =>
            m.role === "system" ? (
              <li key={m.id} className="text-center text-sm text-muted">{m.text}</li>
            ) : (
              <li key={m.id} className={cn("flex", m.role === "owner" && "justify-end")}>
                <div
                  className={cn(
                    "grid max-w-[85%] gap-3 rounded-lg border px-4 py-3",
                    m.role === "owner" ? "border-accent/30 bg-accent/10" : "border-border bg-surface",
                  )}
                >
                  <p className="whitespace-pre-line [overflow-wrap:anywhere]">{m.text}</p>
                  <MessageCard message={m} where={where} />
                </div>
              </li>
            ),
          )}
        </ol>
      ) : null}
      <ScrollToEnd count={messages.length} />
      <div className="sticky bottom-0 grid gap-3 bg-background/90 pb-4 pt-3 backdrop-blur">
        <div className="flex flex-wrap gap-2">
          {EXAMPLES.map((example) => <SendKey key={example} text={example} where={where} />)}
        </div>
        <form action={sendCampaignChat} className="flex gap-3">
          <input type="hidden" name="campaignId" value={campaignId} />
          <input type="hidden" name="returnTo" value={returnTo} />
          <label htmlFor={`chat-text-${campaignId}`} className="sr-only">Message Kerdos</label>
          <Input id={`chat-text-${campaignId}`} name="text" placeholder="Remind now, or ask about this invoice" autoComplete="off" required />
          <Button variant="primary" type="submit">Send</Button>
        </form>
      </div>
    </div>
  );
}
