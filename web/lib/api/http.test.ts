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

  it("posts a chat message as JSON and unwraps the messages", async () => {
    const { calls, fetchImpl } = fakeFetch(() => json({ messages: [{ id: "m1" }] }));
    expect(await api(fetchImpl).sendChat("Invoice Kostas €120")).toEqual([{ id: "m1" }]);
    expect(calls[0]).toMatchObject({ url: "http://go:8080/api/chat", method: "POST" });
    expect(calls[0].headers.get("content-type")).toBe("application/json");
    expect(JSON.parse(calls[0].body!)).toEqual({ text: "Invoice Kostas €120" });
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
});
