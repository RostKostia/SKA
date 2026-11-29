"use server";

import { revalidatePath } from "next/cache";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { getApi } from "@/lib/api";
import { ApiError } from "@/lib/api/client";
import { flash, safePath } from "@/lib/flash";
import { formatMoney, formatMoneyCompact } from "@/lib/format";
import type { ImportResult, ReminderPreview } from "@/lib/api/types";
import { previewNotice, toStoredPreview } from "@/lib/importPreview";
import { ruleFromForm, settingsFromForm } from "@/lib/reminders";
import { currentWebOrigin, endSession, IMPORT_PREVIEW_COOKIE, INVITE_LINK_COOKIE } from "@/lib/session";

const text = (data: FormData, name: string) => String(data.get(name) ?? "").trim();

// A string is a notice. An object can carry an error instead (shown in red) and extra query params.
type Outcome = string | { notice?: string; error?: string; params?: Record<string, string> } | void;

// Runs one backend call for a form, then goes back to the page the form came from with a notice,
// or with the backend's error message.
async function run(data: FormData, work: () => Promise<Outcome>): Promise<never> {
  const returnTo = safePath(data.get("returnTo"));
  let outcome: Outcome;
  try {
    outcome = await work();
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.status === 401) redirect("/login");
    redirect(flash(returnTo, { error: error.message }));
  }
  revalidatePath("/", "layout");
  const notice = typeof outcome === "string" ? outcome : outcome?.notice;
  const error = typeof outcome === "object" ? outcome?.error : undefined;
  const url = new URL(flash(returnTo, { notice, error }), "http://local");
  if (outcome && typeof outcome === "object") {
    for (const [key, value] of Object.entries(outcome.params ?? {})) url.searchParams.set(key, value);
  }
  redirect(url.pathname + url.search);
}

// A message in one campaign's chat.
export async function sendCampaignChat(data: FormData) {
  await run(data, async () => {
    await getApi().sendCampaignChat(text(data, "campaignId"), text(data, "text"));
  });
}

// The Remind button: open the invoice's campaign (making it if there is none) and show its chat, in the
// side panel on the invoices page or on the campaign's own page anywhere else.
export async function openCampaign(data: FormData) {
  const returnTo = safePath(data.get("returnTo"));
  let id: string;
  try {
    id = (await getApi().openCampaign(text(data, "id"))).campaign.id;
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.status === 401) redirect("/login");
    redirect(flash(returnTo, { error: error.message }));
  }
  const back = new URL(returnTo, "http://local");
  if (back.pathname === "/invoices") {
    back.searchParams.set("chat", id);
    redirect(back.pathname + back.search);
  }
  redirect(`/campaigns/${encodeURIComponent(id)}/chat`);
}

export async function cancelInvoice(data: FormData) {
  await run(data, async () => {
    const invoice = await getApi().cancelInvoice(text(data, "id"));
    return `Cancelled ${invoice.number}.`;
  });
}

// The issuer's answer to a payment a client says they made. Accepting is the only way a declared
// payment pays an invoice; declining leaves it unpaid.
export async function acceptPayment(data: FormData) {
  await run(data, async () => {
    const declaration = await getApi().decidePaymentDeclaration(text(data, "id"), "accept");
    return `Confirmed the payment for ${declaration.invoice_number}. The invoice is paid.`;
  });
}

export async function declinePayment(data: FormData) {
  await run(data, async () => {
    const declaration = await getApi().decidePaymentDeclaration(text(data, "id"), "decline");
    return `Declined the payment for ${declaration.invoice_number}. The invoice stays unpaid.`;
  });
}

// Shows the offer (with its fee) before the owner accepts it.
export async function requestOffer(data: FormData) {
  await run(data, async () => {
    const offer = await getApi().createOffer();
    return { params: { offer: offer.id } };
  });
}

export async function acceptOffer(data: FormData) {
  await run(data, async () => {
    const { offer } = await getApi().acceptOffer(text(data, "id"));
    return `${formatMoneyCompact(offer.amount_cents, "EUR")} is on its way to your account.`;
  });
}

// ---------------------------------------------------------------- signing out

export async function signOut() {
  try {
    await getApi().logOut();
  } catch (error) {
    if (!(error instanceof ApiError)) throw error; // unreachable backend: sign out here anyway
  }
  await endSession();
  redirect("/login");
}

export async function signOutEverywhere() {
  try {
    await getApi().logOutEverywhere();
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.status !== 401) redirect(flash("/account", { error: error.message }));
  }
  await endSession();
  redirect(flash("/login", { notice: "You're signed out on every device." }));
}

// ---------------------------------------------------------------- reminders

const field = (data: FormData) => (name: string) => String(data.get(name) ?? "");

export async function saveMyReminders(data: FormData) {
  await run(data, async () => {
    const parsed = settingsFromForm(field(data));
    if ("error" in parsed) throw new ApiError(400, "bad_schedule", parsed.error);
    await getApi().saveMyReminders(parsed.settings);
    return "Saved your reminder schedule.";
  });
}

export async function saveTemplate(data: FormData) {
  await run(data, async () => {
    await getApi().saveReminderTemplate({ kind: text(data, "kind"), tone: text(data, "tone"), subject: text(data, "subject"), body: text(data, "body") });
    return "Saved.";
  });
}

export async function resetTemplate(data: FormData) {
  await run(data, async () => {
    await getApi().resetReminderTemplate(text(data, "kind"), text(data, "tone"));
    return "Back to the standard wording.";
  });
}

// For the editor's live preview and its "send test to me": called from the browser, so they answer
// with a result instead of redirecting.
export async function previewReminder(subject: string, body: string): Promise<ReminderPreview | { error: string }> {
  try {
    return await getApi().previewReminder(subject, body);
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    return { error: error.message };
  }
}

export async function sendTestReminder(subject: string, body: string): Promise<{ sent: true } | { error: string }> {
  try {
    await getApi().sendTestReminder(subject, body);
    return { sent: true };
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    return { error: error.message };
  }
}

export async function saveInvoiceReminder(data: FormData) {
  await run(data, async () => {
    const parsed = ruleFromForm(field(data));
    if ("error" in parsed) throw new ApiError(400, "bad_schedule", parsed.error);
    await getApi().saveInvoiceReminder(text(data, "id"), parsed.rule);
    return "Saved the reminders for this invoice.";
  });
}

export async function resetInvoiceReminder(data: FormData) {
  await run(data, async () => {
    await getApi().resetInvoiceReminder(text(data, "id"));
    return "This invoice follows your reminder settings again.";
  });
}

export async function applyReminders(data: FormData) {
  await run(data, async () => {
    const ids = data.getAll("ids").map(String);
    if (ids.length === 0) throw new ApiError(400, "bad_selection", "Select at least one invoice first.");
    const parsed = ruleFromForm(field(data));
    if ("error" in parsed) throw new ApiError(400, "bad_schedule", parsed.error);
    const updated = await getApi().applyReminderRule(ids, parsed.rule);
    return `Updated the reminders of ${updated} ${updated === 1 ? "invoice" : "invoices"}.`;
  });
}

// Jinius has no user login: connecting an account means a client id and secret, checked with a token
// request on the server. The secret is sent once and never comes back.
export async function connectJinius(data: FormData) {
  await run(data, async () => {
    await getApi().connectJinius({
      environment: text(data, "environment"),
      client_id: text(data, "client_id"),
      client_secret: String(data.get("client_secret") ?? ""),
    });
    return "Connected to Jinius. Your credentials work.";
  });
}

export async function disconnectJinius(data: FormData) {
  await run(data, async () => {
    await getApi().disconnectJinius();
    return "Disconnected from Jinius. Your stored credentials were deleted.";
  });
}

// The opt-out page: the client's own choice, so it needs no sign-in.
export async function optOutOfReminders(data: FormData) {
  await run(data, async () => {
    await getApi().optOut(text(data, "token"));
    return "Done. You will not get these reminders any more.";
  });
}

// Saves the signed-in user's theme. The browser keeps its own copy, so a failure here only means
// the choice does not follow them to another browser.
export async function saveTheme(theme: string): Promise<void> {
  if (theme !== "light" && theme !== "dark" && theme !== "system") return;
  try {
    await getApi().setTheme(theme);
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
  }
}

// ---------------------------------------------------------------- the account page

export async function updateProfile(data: FormData) {
  await run(data, async () => {
    await getApi().updateMe({
      name: text(data, "name"),
      email: text(data, "email"),
      current_password: String(data.get("current_password") ?? "") || undefined,
    });
    return "Saved.";
  });
}

export async function changePassword(data: FormData) {
  await run(data, async () => {
    const next = String(data.get("new_password") ?? "");
    if (next !== String(data.get("confirm_password") ?? "")) {
      throw new ApiError(400, "mismatch", "The two new passwords don't match.");
    }
    await getApi().changePassword(String(data.get("current_password") ?? ""), next);
    return "Password saved. Your other devices are signed out.";
  });
}

export async function linkGoogle() {
  let url: string;
  try {
    const returnTo = new URL("/auth/callback", await currentWebOrigin());
    returnTo.searchParams.set("next", "/account");
    returnTo.searchParams.set("link", "1");
    url = await getApi().linkGoogle(returnTo.toString());
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.status === 401) redirect("/login");
    redirect(flash("/account", { error: error.message }));
  }
  redirect(url);
}

export async function unlinkGoogle(data: FormData) {
  await run(data, async () => {
    await getApi().unlinkGoogle();
    return "Google is disconnected. Sign in with your email and password from now on.";
  });
}

// ---------------------------------------------------------------- the team

export async function inviteMember(data: FormData) {
  await run(data, async () => {
    const { invite, link } = await getApi().invite(text(data, "email"), text(data, "name") || undefined);
    (await cookies()).set(INVITE_LINK_COOKIE, JSON.stringify({ email: invite.email, link }), {
      httpOnly: true,
      sameSite: "lax",
      path: "/team",
      maxAge: 600,
    });
    if (invite.email_status === "sent") return `Invitation sent to ${invite.email}.`;
    if (invite.email_status === "failed") {
      return `The invitation for ${invite.email} is ready, but the email didn't go out (${invite.email_error}). Send them the link below yourself.`;
    }
    return `The invitation for ${invite.email} is ready. The email is on its way.`;
  });
}

export async function revokeInvite(data: FormData) {
  await run(data, async () => {
    await getApi().revokeInvite(text(data, "id"));
    return `The invitation for ${text(data, "email")} is cancelled. Its link no longer works.`;
  });
}

export async function removeMember(data: FormData) {
  await run(data, async () => {
    await getApi().removeMember(text(data, "id"));
    return `${text(data, "name")} can no longer sign in.`;
  });
}

// ---------------------------------------------------------------- Google Sheets (account page, owner only)

// Google comes back through /auth/callback, which shows "Google Drive is connected" or Google's error.
export async function connectDrive() {
  let url: string;
  try {
    const returnTo = new URL("/auth/callback", await currentWebOrigin());
    returnTo.searchParams.set("next", "/account");
    returnTo.searchParams.set("link", "1");
    url = await getApi().connectDrive(returnTo.toString());
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.status === 401) redirect("/login");
    redirect(flash("/account", { error: error.message }));
  }
  redirect(url);
}

export async function disconnectDrive(data: FormData) {
  await run(data, async () => {
    await getApi().disconnectDrive();
    (await cookies()).delete({ name: IMPORT_PREVIEW_COOKIE, path: "/account" });
    return "Google Drive is disconnected. Your spreadsheets stay in your Drive.";
  });
}

export async function exportSheets(data: FormData) {
  await run(data, async () => {
    const res = await getApi().exportSheets();
    return `${res.created ? "Created" : "Updated"} your Google spreadsheet with ${res.tabs.length} tabs. Open it below.`;
  });
}

export async function createImportSheet(data: FormData) {
  await run(data, async () => {
    const res = await getApi().createImportSheet();
    return res.created
      ? "Your import spreadsheet is ready. Open it, fill in the tabs from row 2, then preview the import."
      : "Your import spreadsheet is ready. Any tab that was deleted is back.";
  });
}

const previewCookie = { httpOnly: true, sameSite: "lax" as const, path: "/account", maxAge: 900 };

export async function previewImport(data: FormData) {
  await run(data, async () => {
    const res = await getApi().previewImport();
    (await cookies()).set(IMPORT_PREVIEW_COOKIE, JSON.stringify(toStoredPreview(res)), previewCookie);
    const hasErrors = res.tabs.some((t) => t.errors > 0);
    return hasErrors ? { error: previewNotice(res) } : previewNotice(res);
  });
}

export async function applyImport(data: FormData) {
  await run(data, async () => {
    const jar = await cookies();
    const token = String(data.get("previewToken") ?? "");
    if (!token) throw new ApiError(400, "no_preview", "Preview the import first.");
    try {
      const res = await getApi().applyImport(token);
      jar.delete({ name: IMPORT_PREVIEW_COOKIE, path: "/account" });
      return previewNotice(res);
    } catch (error) {
      // The preview no longer matches the sheet or Kerdos: drop it, so the page asks for a new one.
      if (error instanceof ApiError && (error.code === "import_changed" || error.code === "import_has_errors")) {
        jar.delete({ name: IMPORT_PREVIEW_COOKIE, path: "/account" });
      }
      throw error;
    }
  });
}

// ---------------------------------------------------------------- CSV import (drop zone)

// Called from the drop zone, not a form: the answer goes back to the page instead of a redirect.
export type CsvOutcome = { ok: true; result: ImportResult; notice: string } | { ok: false; error: string; signedOut?: boolean };

async function csvCall(work: () => Promise<ImportResult>): Promise<CsvOutcome> {
  try {
    const result = await work();
    return { ok: true, result, notice: previewNotice(result, "file") };
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    return { ok: false, error: error.message, signedOut: error.status === 401 };
  }
}

export async function previewCsv(content: string): Promise<CsvOutcome> {
  return csvCall(() => getApi().previewCsv(content));
}

export async function applyCsv(content: string, previewToken: string): Promise<CsvOutcome> {
  const out = await csvCall(() => getApi().applyCsv(content, previewToken));
  if (out.ok) revalidatePath("/", "layout");
  return out;
}

// ----------------------------------------------------------------------------- e-invoicing

// Pushes invoices that weren't sent yet to Jinius and pulls back their status (the worker also
// does this every 15 minutes).
export async function syncJinius(data: FormData) {
  await run(data, async () => {
    const res = await getApi().syncJinius();
    if (res.provider !== "jinius") {
      return { error: "Jinius isn't connected, so nothing went to Jinius. Connect it on the Account page (client id and secret), then sync again." };
    }
    const parts = ["Synced with Jinius", `${res.sent} sent`, `${res.updated} updated`];
    if (res.errors.length) return { error: `${parts.join(", ")}. Problems: ${res.errors.join("; ")}` };
    return `${parts.join(", ")}.`;
  });
}

// Brings the invoices that are on Jinius into Kerdos. Reads only: nothing is sent.
export async function importFromJinius(data: FormData) {
  await run(data, async () => {
    const res = await getApi().importFromJinius();
    if (res.provider !== "jinius") {
      return { error: "Jinius isn't connected, so there is nothing to import. Connect it on the Account page, then try again." };
    }
    const parts = [`${res.imported} new`];
    if (res.linked) parts.push(`${res.linked} matched to existing invoices`);
    if (res.existing) parts.push(`${res.existing} already here`);
    if (res.skipped) parts.push(`${res.skipped} skipped (voided or empty)`);
    if (res.emails) parts.push(`${res.emails} emails found`);
    const text = `Imported from Jinius: ${parts.join(", ")}.`;
    return res.errors.length ? { error: `${text} Problems: ${res.errors.join("; ")}` } : text;
  });
}

// Issues every open invoice that isn't on Jinius yet. No second email goes out.
export async function sendAllToJinius(data: FormData) {
  await run(data, async () => {
    const res = await getApi().sendAllToJinius();
    const text = `Sent ${res.sent} invoice${res.sent === 1 ? "" : "s"} to Jinius.`;
    const notes = [...res.skipped.map((s) => `Skipped ${s}`), ...res.errors];
    return notes.length ? { error: `${text} ${notes.join("; ")}.` } : text;
  });
}

// Removes the sample invoices and switches Kerdos to live: mock invoices are refused from now on.
export async function goLive(data: FormData) {
  await run(data, async () => {
    if (text(data, "confirm") !== "yes") return { error: "Tick the box to confirm." };
    const res = await getApi().goLive();
    return `Kerdos is live. Removed ${res.removed} sample invoice${res.removed === 1 ? "" : "s"}; invoices now go only through Jinius.`;
  });
}

// "Pay now" in the Pay this invoice window: Jinius is told and the money leaves the account.
export async function payBill(data: FormData) {
  await run(data, async () => {
    const res = await getApi().payBill(text(data, "invoice_id"));
    const inv = res.invoice;
    const parts = [
      inv.direction === "payable"
        ? `Paid ${formatMoney(inv.amount_cents, inv.currency)} to ${inv.counterparty_name} for ${inv.number}.`
        : `${inv.counterparty_name} paid ${formatMoney(inv.amount_cents, inv.currency)} for ${inv.number}.`,
    ];
    if (res.discount_cents > 0) parts.push(`Your stars saved ${formatMoney(res.discount_cents, inv.currency)}.`);
    if (res.stars_earned > 0) parts.push(`You earned ${res.stars_earned} ★.`);
    if (res.balance_cents !== null) parts.push(`Balance now ${formatMoney(res.balance_cents, "EUR")}.`);
    if (res.jinius === "paid") parts.push("Paid through Jinius OneBank.");
    if (res.jinius === "mock") parts.push("(Mock payment: Jinius wasn't called.)");
    if (res.jinius === "marked_paid") parts.push(`Jinius told: marked as paid (${res.jinius_status ?? "InReview"}), waiting for the supplier to confirm.`);
    if (res.warning) return { error: `${parts.join(" ")} ${res.warning}` };
    return parts.join(" ");
  });
}

// "Delay decision": the invoice stays open in Payable.
export async function delayBill(data: FormData) {
  await run(data, async () => {
    const inv = await getApi().delayBill(text(data, "invoice_id"));
    return `${inv.number} from ${inv.counterparty_name} stays open: decide later.`;
  });
}

// Looks a client's email up on Jinius (called from the invoice form). Returns it, saved, or a note.
export async function findEmailOnJinius(counterpartyId: string): Promise<{ email: string; note: string }> {
  try {
    return await getApi().findJiniusEmail(counterpartyId);
  } catch (error) {
    if (error instanceof ApiError) return { email: "", note: error.message };
    throw error;
  }
}

// A client's VAT number, TIC, registration number and address, checked on Jinius.
export async function saveCounterpartyTax(data: FormData) {
  await run(data, async () => {
    const t = await getApi().saveCounterpartyTax(text(data, "counterparty_id"), {
      vat_number: text(data, "vat_number"),
      tax_id: text(data, "tax_id"),
      reg_number: text(data, "reg_number"),
      address: text(data, "address"),
      city: text(data, "city"),
      postcode: text(data, "postcode"),
      country_code: text(data, "country_code"),
    });
    const note = t.note ? ` ${t.note}` : "";
    return t.on_jinius === false ? { error: `Saved ${t.name}'s tax details.${note}` } : `Saved ${t.name}'s tax details.${note}`;
  });
}

// The "New invoice" form: lines come as JSON from the composer. The invoice is issued on Jinius
// and emailed at once; then its page shows it.
export async function createInvoice(data: FormData) {
  const returnTo = safePath(data.get("returnTo"));
  let notice = "";
  let id = "";
  try {
    const sent = await getApi().createInvoice({
      counterparty_id: text(data, "counterparty_id") || undefined,
      counterparty_name: text(data, "counterparty_name") || undefined,
      lines: JSON.parse(text(data, "lines") || "[]"),
      exemption_reason: text(data, "exemption_reason") || undefined,
      email: text(data, "email") || undefined,
    });
    id = sent.id;
    const where =
      sent.jinius_status === "email_only"
        ? "by email only (the client isn't on Jinius yet)"
        : sent.jinius_status
          ? `on Jinius (${sent.jinius_status}) and by email`
          : "by email";
    const mail = sent.email && sent.email.status !== "sent" ? ` The email ${sent.email.status}: ${sent.email.error ?? ""}` : "";
    notice = `Invoice ${sent.number} sent ${where}.${mail}`;
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.status === 401) redirect("/login");
    redirect(flash(returnTo, { error: error.message }));
  }
  revalidatePath("/", "layout");
  redirect(flash(`/invoices/${id}`, { notice }));
}

// The star menu: spend stars on a discount for the next bill, or move them to the Jinius marketplace.
export async function redeemStars(data: FormData) {
  await run(data, async () => {
    const kind = text(data, "kind") === "transfer" ? "transfer" : "discount";
    const before = (await getApi().getStars()).balance;
    const st = await getApi().redeemStars(kind);
    return kind === "transfer"
      ? `${before} stars are on their way to the Jinius marketplace. Balance now ${st.balance}.`
      : `${st.discount_percent}% off your next bill (up to ${formatMoney(st.discount_max_cents, "EUR")}) is ready. Balance now ${st.balance} stars.`;
  });
}
