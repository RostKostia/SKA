"use server";

import { revalidatePath } from "next/cache";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { getApi } from "@/lib/api";
import { ApiError } from "@/lib/api/client";
import { flash, safePath } from "@/lib/flash";
import { formatMoneyCompact } from "@/lib/format";
import type { ImportResult } from "@/lib/api/types";
import { previewNotice, toStoredPreview } from "@/lib/importPreview";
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

export async function sendChat(data: FormData) {
  await run(data, async () => {
    await getApi().sendChat(text(data, "text"));
  });
}

export async function remindInvoice(data: FormData) {
  await run(data, async () => {
    const message = await getApi().remindInvoice(text(data, "id"));
    return `Reminder sent to ${message.recipient}${message.invoice_number ? ` for ${message.invoice_number}` : ""}.`;
  });
}

export async function cancelInvoice(data: FormData) {
  await run(data, async () => {
    const invoice = await getApi().cancelInvoice(text(data, "id"));
    return `Cancelled ${invoice.number}.`;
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
