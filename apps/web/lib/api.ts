/**
 * API access for the Go core backend.
 *
 * - Server components call `serverFetch`, which forwards the caller's session
 *   cookie to the API directly (server-to-server).
 * - Client components call the same-origin proxy at `/api/bff/*`
 *   (see app/api/bff/[...path]/route.ts), so the session cookie stays on the
 *   web origin and Set-Cookie from the API is relayed back to the browser.
 */
import { cookies } from "next/headers";

export const SESSION_COOKIE = "bl_session";

/** Base URL the server uses to reach the API (internal in Docker). */
export function apiBaseURL(): string {
  return (
    process.env.API_INTERNAL_URL ??
    process.env.NEXT_PUBLIC_API_BASE_URL ??
    "http://localhost:8080"
  );
}

export type Role = "admin" | "analyst" | "viewer";

export interface OrgSummary {
  id: string;
  name: string;
  slug: string;
}

export interface Me {
  user: { id: string; email: string; name: string };
  active_organization: OrgSummary | null;
  role?: Role;
  permissions: string[];
  organizations: { organization: OrgSummary; role: Role }[];
}

/** serverFetch calls the API from a server component, forwarding the session. */
export async function serverFetch(
  path: string,
  init?: RequestInit,
): Promise<Response> {
  const store = await cookies();
  const token = store.get(SESSION_COOKIE)?.value;
  const headers = new Headers(init?.headers);
  if (token) headers.set("Cookie", `${SESSION_COOKIE}=${token}`);
  return fetch(`${apiBaseURL()}${path}`, {
    ...init,
    headers,
    cache: "no-store",
  });
}

/**
 * getMe returns the signed-in caller, or null when unauthenticated or when the
 * API is unreachable (so public pages still render if the backend is down).
 */
export async function getMe(): Promise<Me | null> {
  try {
    const res = await serverFetch("/v1/me");
    if (res.status === 200) return (await res.json()) as Me;
    return null;
  } catch {
    return null;
  }
}
