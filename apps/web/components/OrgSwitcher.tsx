"use client";

import { useRouter } from "next/navigation";
import { api } from "@/lib/client";
import type { Me } from "@/lib/api";

export default function OrgSwitcher({ me }: { me: Me }) {
  const router = useRouter();
  if (me.organizations.length <= 1) {
    return (
      <span className="badge">{me.active_organization?.name ?? "No organization"}</span>
    );
  }
  async function onChange(e: React.ChangeEvent<HTMLSelectElement>) {
    const { ok } = await api("/v1/auth/switch-org", {
      method: "POST",
      body: JSON.stringify({ organization_id: e.target.value }),
    });
    if (ok) router.refresh();
  }
  return (
    <select
      className="select"
      value={me.active_organization?.id ?? ""}
      onChange={onChange}
      aria-label="Active organization"
    >
      {me.organizations.map((o) => (
        <option key={o.organization.id} value={o.organization.id}>
          {o.organization.name}
        </option>
      ))}
    </select>
  );
}
