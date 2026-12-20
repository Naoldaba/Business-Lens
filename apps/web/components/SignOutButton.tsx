"use client";

import { useRouter } from "next/navigation";
import { api } from "@/lib/client";

export default function SignOutButton() {
  const router = useRouter();
  async function signOut() {
    await api("/v1/auth/logout", { method: "POST" });
    router.push("/login");
    router.refresh();
  }
  return (
    <button className="btn" onClick={signOut}>
      Sign out
    </button>
  );
}
