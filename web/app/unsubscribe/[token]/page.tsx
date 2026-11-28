import type { Metadata } from "next";
import { Suspense } from "react";
import { optOutOfReminders } from "@/app/(app)/actions";
import { AuthCard, AuthCardFallback } from "@/components/AuthCard";
import { ErrorPanel } from "@/components/ErrorPanel";
import { FlashBanner } from "@/components/FlashBanner";
import { Button } from "@/components/ui/Button";
import { getApi } from "@/lib/api";
import { ApiError } from "@/lib/api/client";

export const metadata: Metadata = { title: "Opt out of reminders · Kerdos" };

// A client's own choice from the link in a reminder email: it needs no sign-in.
export const instant = false;

async function UnsubscribeContent({ params }: { params: Promise<{ token: string }> }) {
  const { token } = await params;
  let info;
  try {
    info = await getApi().getOptOut(token);
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    return error.status === 404 ? (
      <AuthCard title="This link doesn't work" description="It may be mistyped or out of date. If you still get reminders you don't want, reply to one and ask to stop.">
        {null}
      </AuthCard>
    ) : (
      <ErrorPanel error={error} />
    );
  }
  return (
    <AuthCard
      title={info.opted_out ? "You have opted out" : "Stop these reminders?"}
      description={
        info.opted_out
          ? `You will not get payment reminders from ${info.company} any more.`
          : `Stop payment reminders from ${info.company} for ${info.client}. Invoices you already received are not cancelled.`
      }
    >
      <Suspense fallback={null}>
        <FlashBanner className="" />
      </Suspense>
      {info.opted_out ? null : (
        <form action={optOutOfReminders} className="grid gap-3">
          <input type="hidden" name="token" value={token} />
          <input type="hidden" name="returnTo" value={`/unsubscribe/${encodeURIComponent(token)}`} />
          <Button type="submit" variant="primary">Stop the reminders</Button>
        </form>
      )}
    </AuthCard>
  );
}

export default function UnsubscribePage(props: { params: Promise<{ token: string }> }) {
  return (
    <main className="grid min-h-screen place-items-center px-4 py-10">
      <Suspense fallback={<AuthCardFallback />}>
        <UnsubscribeContent {...props} />
      </Suspense>
    </main>
  );
}
