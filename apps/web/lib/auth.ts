import { getMe, type Me } from "@/lib/api";

/**
 * Session helpers for server components. Phase 1 resolves the real session by
 * calling the Go API's /v1/me with the forwarded session cookie.
 */
export async function getSession(): Promise<{ signedIn: boolean; me: Me | null }> {
  const me = await getMe();
  return { signedIn: me !== null, me };
}
