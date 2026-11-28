import { describe, expect, it } from "vitest";
import { ApiError } from "./client";
import { createHttpApi } from "./http";

type Call = { url: string; method: string; headers: Headers; body: string | null };

function fakeFetch(respond: () => Response | Promise<Response>) {
  const calls: Call[] = [];
  const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({
      url: String(input),
      method: init?.method ?? "GET",
      headers: new Headers(init?.headers),
      body: typeof init?.body === "string" ? init.body : null,
    });
    return respond();
  }) as typeof fetch;
  return { calls, fetchImpl };
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
const api = (fetchImpl: typeof fetch, baseUrl = "http://go:8080") => createHttpApi({ baseUrl, fetch: fetchImpl });

describe("createHttpApi (Go backend routes)", () => {
  it("reads the signed-in user from /api/me", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ id: "u1", name: "Owner" }));
    expect(await api(fetchImpl).getMe()).toMatchObject({ name: "Owner" });
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/me", method: "GET" });
  });

  it("calls the Google Sheets export and import routes", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ url: "https://accounts.google.com/x", ready: true, tabs: [], rows: [] }));
    const client = api(fetchImpl);
    expect(await client.connectDrive("http://localhost:3000/auth/callback")).toBe("https://accounts.google.com/x");
    await client.exportSheets();
    await client.createImportSheet();
    await client.previewImport();
    await client.applyImport("tok");
    expect(calls.map((c) => `${c.method} ${new URL(c.url).pathname}`)).toEqual([
      "POST /api/exports/sheets/connect",
      "POST /api/exports/sheets",
      "POST /api/imports/sheets/template",
      "POST /api/imports/sheets/preview",
      "POST /api/imports/sheets/apply",
    ]);
    expect(JSON.parse(calls[0].body!)).toEqual({ return_to: "http://localhost:3000/auth/callback" });
    expect(JSON.parse(calls[4].body!)).toEqual({ preview_token: "tok" });
  });

  it("sends a CSV's content for preview and apply, and reads a template as text", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ ready: true, tabs: [], rows: [] }));
    await api(fetchImpl).previewCsv("Name\nX\n");
    await api(fetchImpl).applyCsv("Name\nX\n", "tok");
    expect(calls.map((c) => [c.method, new URL(c.url).pathname, JSON.parse(c.body!)])).toEqual([
      ["POST", "/api/imports/csv/preview", { content: "Name\nX\n" }],
      ["POST", "/api/imports/csv/apply", { content: "Name\nX\n", preview_token: "tok" }],
    ]);
    const text = fakeFetch(() => new Response("Invoice,Date\n", { status: 200, headers: { "content-type": "text/csv" } }));
    expect(await api(text.fetchImpl).getCsvTemplate("payments")).toBe("Invoice,Date\n");
    expect(text.calls[0].url).toBe("http://go:8080/api/imports/csv/template?kind=payments");
  });

  it("keeps a path prefix in the base URL and tolerates a trailing slash", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({}));
    await api(fetchImpl, "http://gateway/kerdos/").getMe();
    expect(calls[0].url).toBe("http://gateway/kerdos/api/me");
  });

  it("filters invoices by direction and status and unwraps the list", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ invoices: [{ id: "inv_1" }] }));
    expect(await api(fetchImpl).listInvoices({ direction: "payable", status: "overdue" })).toEqual([{ id: "inv_1" }]);
    const url = new URL(calls[0].url);
    expect(url.pathname).toBe("/api/invoices");
    expect(url.searchParams.get("direction")).toBe("payable");
    expect(url.searchParams.get("status")).toBe("overdue");
  });

  it("leaves out filters that are not set", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ invoices: [] }));
    await api(fetchImpl).listInvoices();
    expect(calls[0].url).toBe("http://go:8080/api/invoices");
  });

  it("opens an invoice's reminder campaign", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ campaign: { id: "c1", invoice_id: "i 1" }, created: true }));
    expect(await api(fetchImpl).openCampaign("i 1")).toMatchObject({ campaign: { id: "c1" }, created: true });
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/invoices/i%201/campaign", method: "POST" });
  });

  it("reads a campaign's own chat", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ messages: [{ id: "m1" }] }));
    expect(await api(fetchImpl).listCampaignChat("c1")).toEqual([{ id: "m1" }]);
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/campaigns/c1/chat", method: "GET" });
  });

  it("posts a chat message to one campaign as JSON and unwraps the messages", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ messages: [{ id: "m1" }] }));
    expect(await api(fetchImpl).sendCampaignChat("c1", "Remind now")).toEqual([{ id: "m1" }]);
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/campaigns/c1/chat", method: "POST" });
    expect(calls[0].headers.get("content-type")).toBe("application/json");
    expect(JSON.parse(calls[0].body!)).toEqual({ text: "Remind now" });
  });

  it("encodes ids in paths", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ offer: {}, forecast: {} }));
    await api(fetchImpl).acceptOffer("a/b c");
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/financing/offers/a%2Fb%20c/accept", method: "POST" });
  });

  it("forwards the session cookie when there is one", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({}));
    await createHttpApi({ baseUrl: "http://go:8080", getCookie: async () => "kerdos_session=abc", fetch: fetchImpl }).getMe();
    expect(calls[0].headers.get("cookie")).toBe("kerdos_session=abc");
  });

  it("turns the backend's error body into an ApiError", async () => {
    const { fetchImpl } = fakeFetch(() => json({ error: { code: "already_decided", message: "Already accepted." } }, 409));
    const err = await api(fetchImpl).acceptOffer("o1").catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 409, code: "already_decided", message: "Already accepted." });
  });

  it("turns a non-JSON server error into an unexpected ApiError", async () => {
    const { fetchImpl } = fakeFetch(() => new Response("<html>oops</html>", { status: 502 }));
    expect(await api(fetchImpl).getMe().catch((e) => e)).toMatchObject({ status: 502, code: "unexpected" });
  });

  it("reports an unreachable backend as status 0", async () => {
    const fetchImpl = (async () => {
      throw new TypeError("fetch failed");
    }) as typeof fetch;
    expect(await api(fetchImpl).getMe().catch((e) => e)).toMatchObject({ status: 0, code: "unreachable" });
  });
});

describe("createHttpApi (accounts)", () => {
  it("signs in with a password and asks the backend for the session token", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ user: { id: "u1" }, token: "tok" }));
    expect(await api(fetchImpl).logIn("anna@example.com", "pw")).toEqual({ user: { id: "u1" }, token: "tok" });
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/auth/login", method: "POST" });
    expect(calls[0].headers.get("x-kerdos-return-token")).toBe("1");
    expect(JSON.parse(calls[0].body!)).toEqual({ email: "anna@example.com", password: "pw" });
  });

  it("resolves an empty 204 reply", async () => {
    const { calls, fetchImpl } = fakeFetch(() => new Response(null, { status: 204 }));
    await expect(api(fetchImpl).logOut()).resolves.toBeUndefined();
    await api(fetchImpl).removeMember("a/b");
    expect(calls[1]).toMatchObject({ url: "http://go:8080/api/team/members/a%2Fb", method: "DELETE" });
  });

  it("updates the profile with PATCH and starts Google with a return address", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ url: "https://accounts.google.com/o/oauth2/v2/auth?x=1" }));
    await api(fetchImpl).updateMe({ name: "Anna" });
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/me", method: "PATCH" });
    expect(await api(fetchImpl).startGoogle("http://localhost:3000/auth/callback?next=%2F", "inv")).toMatch(/^https:\/\/accounts\.google\.com\//);
    expect(JSON.parse(calls[1].body!)).toEqual({ return_to: "http://localhost:3000/auth/callback?next=%2F", invite: "inv" });
  });

  it("reports a signed-out 401 with the backend's code", async () => {
    const { fetchImpl } = fakeFetch(() => json({ error: { code: "signed_out", message: "Sign in to continue." } }, 401));
    await expect(api(fetchImpl).getTeam()).rejects.toMatchObject({ status: 401, code: "signed_out" });
  });

  it("lists the payments declared by clients that wait for an answer", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ declarations: [{ id: "d1", invoice_id: "inv_1" }] }));
    expect(await api(fetchImpl).listPaymentDeclarations()).toEqual([{ id: "d1", invoice_id: "inv_1" }]);
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/payment-declarations", method: "GET" });
  });

  it("answers a declared payment with accept or decline, never with a direct paid", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ id: "d1", status: "accepted" }));
    await api(fetchImpl).decidePaymentDeclaration("d1", "accept");
    await api(fetchImpl).decidePaymentDeclaration("d1", "decline");
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "POST http://go:8080/api/payment-declarations/d1/accept",
      "POST http://go:8080/api/payment-declarations/d1/decline",
    ]);
  });

  it("reads and saves the user's own reminder settings", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ settings: { every_days: 3 }, templates: [], placeholders: ["amount"] }));
    expect(await api(fetchImpl).getMyReminders()).toMatchObject({ placeholders: ["amount"] });
    await api(fetchImpl).saveMyReminders({ enabled: true, before_due_days: [7], on_due_date: true, first_after_due_days: 3, every_days: 3, max_reminders: 5, timezone: "Asia/Nicosia", quiet_from: "21:00", quiet_to: "08:00" });
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual(["GET http://go:8080/api/reminders/mine", "PUT http://go:8080/api/reminders/mine"]);
    expect(JSON.parse(calls[1].body!)).toMatchObject({ before_due_days: [7], timezone: "Asia/Nicosia" });
  });

  it("saves, resets, previews and test-sends a reminder wording", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ ok: true }));
    const client = api(fetchImpl);
    await client.saveReminderTemplate({ kind: "overdue", tone: "firm", subject: "S", body: "B" });
    await client.resetReminderTemplate("overdue", "firm");
    await client.previewReminder("S", "B");
    await client.sendTestReminder("S", "B");
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "PUT http://go:8080/api/reminders/templates",
      "DELETE http://go:8080/api/reminders/templates?kind=overdue&tone=firm",
      "POST http://go:8080/api/reminders/preview",
      "POST http://go:8080/api/reminders/test",
    ]);
  });

  it("lists the reminder schedule and sets one invoice's override or many at once", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ reminders: [{ invoice_id: "i1" }], updated: 2, ok: true }));
    const client = api(fetchImpl);
    expect(await client.getReminderSchedule()).toEqual([{ invoice_id: "i1" }]);
    await client.saveInvoiceReminder("i 1", { every_days: 7 });
    await client.resetInvoiceReminder("i 1");
    await client.applyReminderRule(["i1", "i2"], { every_days: 7 });
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "GET http://go:8080/api/reminders/schedule",
      "PUT http://go:8080/api/invoices/i%201/reminders",
      "DELETE http://go:8080/api/invoices/i%201/reminders",
      "POST http://go:8080/api/reminders/apply",
    ]);
    expect(JSON.parse(calls[3].body!)).toEqual({ invoice_ids: ["i1", "i2"], rule: { every_days: 7 } });
  });

  it("reads, saves and removes the Jinius connection", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ connected: true, secret_mask: "••••••••" }));
    const client = api(fetchImpl);
    expect(await client.getJinius()).toMatchObject({ connected: true });
    await client.connectJinius({ environment: "integration", client_id: "id", client_secret: "shh" });
    await client.disconnectJinius();
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "GET http://go:8080/api/me/jinius",
      "PUT http://go:8080/api/me/jinius",
      "DELETE http://go:8080/api/me/jinius",
    ]);
    expect(JSON.parse(calls[1].body!)).toEqual({ environment: "integration", client_id: "id", client_secret: "shh" });
  });

  it("reads and uses the opt-out link", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ client: "Maria", company: "Studio", opted_out: false }));
    expect(await api(fetchImpl).getOptOut("tok")).toMatchObject({ client: "Maria" });
    await api(fetchImpl).optOut("tok");
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual(["GET http://go:8080/api/unsubscribe/tok", "POST http://go:8080/api/unsubscribe/tok"]);
  });

  it("lists bank statement lines that may match an invoice", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ suggestions: [{ id: "s1" }] }));
    expect(await api(fetchImpl).listPaymentSuggestions()).toEqual([{ id: "s1" }]);
    expect(calls[0].url).toBe("http://go:8080/api/payment-suggestions");
  });
});
