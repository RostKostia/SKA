"use client";

import { Check, ChevronUp, Percent, Star, Store } from "lucide-react";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";
import { redeemStars } from "@/app/(app)/actions";
import { Badge } from "@/components/ui/Badge";
import { formatMoney } from "@/lib/format";
import type { Stars } from "@/lib/api/types";

// One way to spend stars: a row like the menu's own links, with what it costs underneath.
function Choice({ kind, returnTo, icon, title, detail }: { kind: "discount" | "transfer"; returnTo: string; icon: ReactNode; title: string; detail?: string }) {
  return (
    <form action={redeemStars}>
      <input type="hidden" name="kind" value={kind} />
      <input type="hidden" name="returnTo" value={returnTo} />
      <button
        type="submit"
        className="flex w-full items-center gap-3 rounded-md px-3 py-2 text-left transition-colors hover:bg-border"
      >
        <span aria-hidden="true" className="grid size-8 shrink-0 place-items-center rounded-md border border-border bg-surface text-accent">
          {icon}
        </span>
        <span className="grid min-w-0 text-sm">
          <span className="font-medium">{title}</span>
          {detail ? <span className="text-xs text-muted">{detail}</span> : null}
        </span>
      </button>
    </form>
  );
}

// The star counter in the menu. Stars become usable at to_redeem (100): until then it shows how far
// there is to go, from then on pressing it opens the two things they can be spent on. A bought
// discount that is waiting for the next bill is marked in green, on the counter and inside.
export function StarMenu({ stars }: { stars: Stars }) {
  const returnTo = usePathname();
  const active = stars.balance >= stars.to_redeem;
  const discount = stars.next_discount;

  return (
    <details className="group grid gap-2">
      <summary
        title="Stars you earn by paying invoices early"
        className="flex cursor-pointer list-none items-center gap-2 rounded-md px-3 py-2 text-sm font-medium transition-colors hover:bg-surface-raised [&::-webkit-details-marker]:hidden"
      >
        <Star className="size-4 fill-warning text-warning" aria-hidden="true" />
        <span className="tabular-nums">{stars.balance}</span>
        {active ? null : <span className="tabular-nums text-muted">/ {stars.to_redeem}</span>}
        {discount ? <Badge tone="success">{discount.percent}% off</Badge> : null}
        <ChevronUp className="ml-auto size-4 text-muted transition-transform group-open:rotate-180" aria-hidden="true" />
      </summary>
      <div className="grid gap-1 rounded-lg border border-border bg-surface-raised p-1">
        {discount ? (
          <div className="flex items-start gap-2 rounded-md border border-success/40 bg-success/10 px-3 py-2 text-success">
            <Check className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <p className="text-sm">
              <span className="font-medium">
                Discount active{stars.discounts_ready > 1 ? ` (${stars.discounts_ready})` : ""}
              </span>
              <span className="block text-xs">
                {discount.percent}% off your next bill, up to {formatMoney(discount.max_cents, "EUR")}
              </span>
            </p>
          </div>
        ) : null}
        {active ? (
          <>
            <Choice
              kind="discount"
              returnTo={returnTo}
              icon={<Percent className="size-4" />}
              title={`Invoice discount (${stars.discount_percent}%)`}
            />
            <Choice kind="transfer" returnTo={returnTo} icon={<Store className="size-4" />} title="Marketplace" detail="All your ★ · to Jinius" />
          </>
        ) : (
          <p className="px-3 py-2 text-xs text-muted">
            Collect {stars.to_redeem - stars.balance} more stars to spend them on an invoice discount or the Jinius marketplace.
          </p>
        )}
      </div>
    </details>
  );
}
