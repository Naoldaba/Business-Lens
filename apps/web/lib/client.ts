"use client";

/** Browser-side helper to call the Go API through the same-origin BFF proxy. */
export async function api<T = unknown>(
  path: string,
  init?: RequestInit,
): Promise<{ ok: boolean; status: number; data: T | null; error: string | null }> {
  const res = await fetch(`/api/bff${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
  });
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
    const d = data as { error?: { message?: string } } | null;
    error = d?.error?.message ?? `request failed (${res.status})`;
  }
  return { ok: res.ok, status: res.status, data: (data as T) ?? null, error };
}
