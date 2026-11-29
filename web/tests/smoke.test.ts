import type { ReactElement } from "react";
import { renderToReadableStream } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

// One smoke test per main page: the page is rendered on the server against a fake backend
// (tests/fakeBackend.ts) and must show its heading and its data, not an error panel.

vi.mock("@/lib/api", async () => {
  const { createHttpApi } = await import("@/lib/api/http");
  const { fakeFetch } = await import("./fakeBackend");
  return { getApi: () => createHttpApi({ baseUrl: "http://api.test", fetch: fakeFetch }) };
});
vi.mock("next/headers", () => ({ cookies: async () => ({ get: () => undefined }) }));
vi.mock("next/navigation", () => ({
  redirect: (to: string) => {
    throw new Error(`redirected to ${to}`);
  },
  notFound: () => {
    throw new Error("not found");
  },
  usePathname: () => "/",
  useRouter: () => ({ push: () => {}, replace: () => {}, refresh: () => {} }),
  useSearchParams: () => new URLSearchParams(),
}));

async function render(element: ReactElement): Promise<string> {
  const stream = await renderToReadableStream(element);
  await stream.allReady;
  return new Response(stream).text();
}

const noParams = { searchParams: Promise.resolve({}) };

describe("main pages render against the API's answers", () => {
  it("overview", async () => {
    const { default: Page } = await import("@/app/(app)/page");
    const html = await render(Page());
    expect(html).toContain("Cyprus Insurance");
    expect(html).not.toContain("not_faked");
  });

  it("invoices", async () => {
    const { default: Page } = await import("@/app/(app)/invoices/page");
    const html = await render(Page(noParams));
    expect(html).toContain("KRD-2026-0004");
  });

  it("receivables", async () => {
    const { default: Page } = await import("@/app/(app)/debtors/page");
    const html = await render(Page());
    expect(html).toContain("Outstanding receivables");
    expect(html).toContain("Cyprus Insurance");
  });

  it("forecast", async () => {
    const { default: Page } = await import("@/app/(app)/forecast/page");
    const html = await render(Page(noParams));
    expect(html).toContain("Your balance stays positive");
  });

  it("estimate", async () => {
    const { default: Page } = await import("@/app/(app)/estimate/page");
    const html = await render(Page(noParams));
    expect(html).toContain("This is an estimate, not a forecast.");
    expect(html).toContain("Utilities every month");
    expect(html).not.toContain("not_faked");
  });

  it("reminders", async () => {
    const { default: Page } = await import("@/app/(app)/reminders/page");
    const html = await render(Page());
    expect(html).toContain("Before the due date");
  });

  it("reminder chat", async () => {
    const { default: Page } = await import("@/app/(app)/campaigns/[id]/chat/page");
    const html = await render(Page({ params: Promise.resolve({ id: "camp1" }) }));
    expect(html).toContain("I reminded Cyprus Insurance");
  });

  it("team", async () => {
    const { default: Page } = await import("@/app/(app)/team/page");
    const html = await render(Page());
    expect(html).toContain("Andreas Kostas");
  });

  it("account", async () => {
    const { default: Page } = await import("@/app/(app)/account/page");
    const html = await render(Page());
    expect(html).toContain("owner@example.com");
    expect(html).toContain("Sign in to Jinius"); // the Jinius form is behind this banner
  });

  it("menu shows the user's stars", async () => {
    const { fake, owner } = await import("./fakeBackend");
    fake("GET /api/auth/status", { mode: "accounts", needs_setup: false, google: false, user: owner });
    const { Shell } = await import("@/components/Shell");
    let html: string;
    try {
      html = await render(await Shell({ children: null }));
    } finally {
      fake("GET /api/auth/status", { mode: "accounts", needs_setup: false, google: false, user: null });
    }
    expect(html).toContain("135");
    expect(html).toContain("Stars you earn");
    const text = html.replace(/<!-- -->/g, "");
    expect(text).toContain("Invoice discount (5%)");
    expect(text).toContain("Marketplace");
    expect(text).toContain("Discount active");
    expect(text).toContain("5% off your next bill, up to €50.00");
  });

  it("stars can be spent only from 100", async () => {
    const { fake, owner } = await import("./fakeBackend");
    fake("GET /api/auth/status", { mode: "accounts", needs_setup: false, google: false, user: owner });
    fake("GET /api/me/stars", { balance: 35, discounts_ready: 0, to_redeem: 100, discount_percent: 5, discount_max_cents: 5000, next_discount: null, history: [] });
    let html: string;
    try {
      const { Shell } = await import("@/components/Shell");
      html = (await render(await Shell({ children: null }))).replace(/<!-- -->/g, "");
    } finally {
      fake("GET /api/auth/status", { mode: "accounts", needs_setup: false, google: false, user: null });
      fake("GET /api/me/stars", { balance: 135, discounts_ready: 1, to_redeem: 100, discount_percent: 5, discount_max_cents: 5000, next_discount: { percent: 5, max_cents: 5000 }, history: [] });
    }
    expect(html).toContain("/ 100");
    expect(html).toContain("Collect 65 more stars");
    expect(html).not.toContain("Invoice discount");
    expect(html).not.toContain(">Marketplace<");
  });

  it("sign in", async () => {
    const { default: Page } = await import("@/app/(auth)/login/page");
    const html = await render(Page(noParams));
    expect(html).toContain("Sign in");
  });
});
