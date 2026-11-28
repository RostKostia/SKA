import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";
import { CampaignChat } from "@/components/chat/CampaignChat";
import { PageFallback } from "@/components/PageFallback";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/Button";

export const metadata: Metadata = { title: "Reminder chat · Kerdos" };

// Behind the session-reading shell, so this page blocks on the server instead of prerendering instantly.
export const instant = false;

// The chat of one reminder campaign, by its own link: what emails and notifications point to.
async function CampaignChatPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return (
    <div className="mx-auto grid max-w-3xl grid-cols-[minmax(0,1fr)] gap-6">
      <PageHeader
        title="Reminder chat"
        description="Everything about this invoice's reminders."
        actions={
          <Button asChild>
            <Link href="/invoices">Back to invoices</Link>
          </Button>
        }
      />
      <CampaignChat campaignId={id} returnTo={`/campaigns/${encodeURIComponent(id)}/chat`} />
    </div>
  );
}

export default function Page(props: { params: Promise<{ id: string }> }) {
  return (
    <Suspense fallback={<PageFallback />}>
      <CampaignChatPage {...props} />
    </Suspense>
  );
}
