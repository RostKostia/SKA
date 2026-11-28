import type { NextRequest } from "next/server";
import { getApi } from "@/lib/api";
import { ApiError } from "@/lib/api/client";

const error = (status: number, code: string, message: string) => Response.json({ code, message }, { status });

// An empty import file (just the column names) for the CSV drop zone, from the backend.
export async function GET(request: NextRequest) {
  const kind = request.nextUrl.searchParams.get("kind") ?? "";
  if (!["clients", "payments", "cashflows"].includes(kind)) {
    return error(400, "bad_request", "kind must be clients, payments or cashflows.");
  }
  try {
    const csv = await getApi().getCsvTemplate(kind);
    return new Response(csv, {
      headers: {
        "content-type": "text/csv; charset=utf-8",
        "content-disposition": `attachment; filename="kerdos-import-${kind}.csv"`,
      },
    });
  } catch (e) {
    if (!(e instanceof ApiError)) throw e;
    return error(e.status === 0 ? 502 : e.status, e.code, e.message);
  }
}
