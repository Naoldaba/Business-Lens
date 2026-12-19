import { cookies } from "next/headers";

/**
 * Auth-aware routing stub (Phase 0).
 *
 * Real authentication (OIDC / JWT sessions) lands in Phase 1. For now this
 * reads a session cookie so the layout can branch on signed-in vs signed-out
 * without committing to an auth provider yet.
 */
export async function getSession(): Promise<{ signedIn: boolean }> {
  const store = await cookies();
  const token = store.get("bl_session")?.value;
  return { signedIn: Boolean(token) };
}
