"use client";

/** Shown when the request never reaches the server (offline, DNS, API down). */
export const NETWORK_ERROR_MESSAGE =
  "Can't reach the server right now. Check your connection and try again.";

/**
 * Plain-language fallback for an HTTP status, used only when the API did not
 * return a human-readable message of its own. Keeps users from ever seeing bare
 * codes like "request failed (500)".
 */
export function friendlyStatusMessage(status: number): string {
  switch (status) {
    case 400:
      return "Something about that request wasn't right. Please check your input and try again.";
    case 401:
      return "Your session has expired. Please sign in again.";
    case 403:
      return "You don't have permission to do that.";
    case 404:
      return "We couldn't find what you were looking for.";
    case 409:
      return "That conflicts with something that already exists.";
    case 413:
      return "That file or request is too large.";
    case 422:
      return "We couldn't process that. Please check your input and try again.";
    case 429:
      return "Too many requests. Please wait a moment and try again.";
    case 503:
      return "The service is temporarily unavailable. Please try again in a moment.";
    default:
      if (status >= 500) return "Something went wrong on our end. Please try again.";
      return "That didn't work. Please try again.";
  }
}

/** Browser-side helper to call the Go API through the same-origin BFF proxy. */
export async function api<T = unknown>(
  path: string,
  init?: RequestInit,
): Promise<{ ok: boolean; status: number; data: T | null; error: string | null }> {
  let res: Response;
  try {
    res = await fetch(`/api/bff${path}`, {
      ...init,
      headers: {
        "Content-Type": "application/json",
        ...(init?.headers ?? {}),
      },
    });
  } catch {
    // fetch rejects (raw TypeError) when the request never reaches the server.
    // Return a calm message instead of letting the technical error surface.
    return { ok: false, status: 0, data: null, error: NETWORK_ERROR_MESSAGE };
  }

  let data: unknown = null;
  const text = await res.text();
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  let error: string | null = null;
  if (!res.ok) {
    // Prefer the API's own message (already user-facing), else a friendly
    // fallback for the status — never a bare "request failed (code)".
    const serverMessage = (data as { error?: { message?: string } } | null)?.error?.message;
    error = serverMessage?.trim() || friendlyStatusMessage(res.status);
  }
  return { ok: res.ok, status: res.status, data: (data as T) ?? null, error };
}
