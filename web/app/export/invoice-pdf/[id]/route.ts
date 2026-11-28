import { cookies } from "next/headers";
import type { NextRequest } from "next/server";
import { apiBaseUrl, SESSION_COOKIE } from "@/lib/api/config";

// The invoice PDF (the same file that rides on the invoice email and the reminders), passed
// through from the backend with the session. ?download=1 saves it instead of opening it.
export async function GET(request: NextRequest, ctx: { params: Promise<{ id: string }> }) {
  const { id } = await ctx.params;
  if (!/^[0-9a-f-]{36}$/i.test(id)) return Response.json({ code: "not_found", message: "No such invoice." }, { status: 404 });
  const session = (await cookies()).get(SESSION_COOKIE);
  const url = new URL(`${apiBaseUrl(process.env)}/api/invoices/${id}/pdf`);
  if (request.nextUrl.searchParams.get("download") === "1") url.searchParams.set("download", "1");
  let res: Response;
  try {
    res = await fetch(url, {
      headers: session ? { cookie: `${SESSION_COOKIE}=${session.value}` } : {},
      cache: "no-store",
    });
  } catch {
    return Response.json({ code: "backend_unreachable", message: "The Kerdos server is not reachable." }, { status: 502 });
  }
  if (!res.ok) {
    return new Response(await res.text(), { status: res.status, headers: { "content-type": "application/json" } });
  }
  return new Response(res.body, {
    headers: {
      "content-type": "application/pdf",
      "content-disposition": res.headers.get("content-disposition") ?? `inline; filename="invoice.pdf"`,
      "cache-control": "no-store",
    },
  });
}
