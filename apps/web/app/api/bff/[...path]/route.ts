/**
 * Same-origin proxy to the Go core backend.
 *
 * Client components call `/api/bff/<api-path>`; this handler forwards the
 * request (method, body, cookies) to the API and relays the response —
 * including Set-Cookie — so the session cookie lives on the web origin and the
 * browser never talks to the API cross-origin. This keeps cookie handling
 * simple and SameSite-safe in development and production alike.
 */
import { NextRequest } from "next/server";
import { apiBaseURL } from "@/lib/api";

export const dynamic = "force-dynamic";

async function proxy(req: NextRequest, path: string[]): Promise<Response> {
  const target = `${apiBaseURL()}/${path.join("/")}${req.nextUrl.search}`;

  const headers = new Headers();
  const cookie = req.headers.get("cookie");
  if (cookie) headers.set("cookie", cookie);
  const contentType = req.headers.get("content-type");
  if (contentType) headers.set("content-type", contentType);
  const corr = req.headers.get("x-correlation-id");
  if (corr) headers.set("x-correlation-id", corr);

  const method = req.method;
  // Forward the body as raw bytes, not text, so binary uploads (e.g. .xlsx file
  // imports) pass through the proxy intact.
  const body =
    method === "GET" || method === "HEAD" ? undefined : await req.arrayBuffer();

  const apiRes = await fetch(target, {
    method,
    headers,
    body,
    redirect: "manual",
    cache: "no-store",
  });

  const resHeaders = new Headers();
  const ct = apiRes.headers.get("content-type");
  if (ct) resHeaders.set("content-type", ct);
  // Relay Set-Cookie so logins/logouts update the browser's session cookie.
  const setCookie = apiRes.headers.get("set-cookie");
  if (setCookie) resHeaders.set("set-cookie", setCookie);

  return new Response(apiRes.body, {
    status: apiRes.status,
    headers: resHeaders,
  });
}

type Ctx = { params: Promise<{ path: string[] }> };

export async function GET(req: NextRequest, ctx: Ctx) {
  return proxy(req, (await ctx.params).path);
}
export async function POST(req: NextRequest, ctx: Ctx) {
  return proxy(req, (await ctx.params).path);
}
export async function PUT(req: NextRequest, ctx: Ctx) {
  return proxy(req, (await ctx.params).path);
}
export async function PATCH(req: NextRequest, ctx: Ctx) {
  return proxy(req, (await ctx.params).path);
}
export async function DELETE(req: NextRequest, ctx: Ctx) {
  return proxy(req, (await ctx.params).path);
}
