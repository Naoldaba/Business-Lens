"use client";

import { useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api, friendlyStatusMessage, NETWORK_ERROR_MESSAGE } from "@/lib/client";
import type { OrgSettings } from "@/lib/api";

const TIMEZONES = [
  "UTC",
  "America/Los_Angeles (UTC-08:00)",
  "America/Denver (UTC-07:00)",
  "America/Chicago (UTC-06:00)",
  "America/New_York (UTC-05:00)",
  "America/Sao_Paulo (UTC-03:00)",
  "Europe/London (UTC+00:00)",
  "Europe/Paris (UTC+01:00)",
  "Europe/Berlin (UTC+01:00)",
  "Africa/Addis_Ababa (UTC+03:00)",
  "Africa/Nairobi (UTC+03:00)",
  "Asia/Dubai (UTC+04:00)",
  "Asia/Kolkata (UTC+05:30)",
  "Asia/Singapore (UTC+08:00)",
  "Asia/Tokyo (UTC+09:00)",
  "Australia/Sydney (UTC+11:00)",
];

const MONTHS = [
  "January", "February", "March", "April", "May", "June",
  "July", "August", "September", "October", "November", "December",
];

const CURRENCIES = ["USD", "EUR", "GBP", "JPY", "CAD", "AUD", "INR", "BRL", "NGN", "ETB", "KES", "ZAR", "AED", "SGD", "CNY"];

const DEFAULT_ACCENT = "#ff8a4c";
const ROLE_LABELS: Record<string, string> = { admin: "Admins", analyst: "Analysts", viewer: "Viewers" };

export default function SettingsClient({
  org,
  canManage,
}: {
  org: OrgSettings;
  canManage: boolean;
}) {
  const router = useRouter();

  const [name, setName] = useState(org.name);
  const [accent, setAccent] = useState(org.accent_color || "");
  const [timezone, setTimezone] = useState(org.timezone || "UTC");
  const [fiscalMonth, setFiscalMonth] = useState(org.fiscal_year_start_month || 1);
  const [currency, setCurrency] = useState(org.currency || "");
  const [webhook, setWebhook] = useState(org.alert_webhook_url || "");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);

  // --- Logo ---
  const fileRef = useRef<HTMLInputElement>(null);
  const [logoUrl, setLogoUrl] = useState(org.logo_url ? `/api/bff${org.logo_url}` : "");
  const [logoBusy, setLogoBusy] = useState(false);

  const tzOptions = TIMEZONES.includes(timezone) ? TIMEZONES : [timezone, ...TIMEZONES];
  const currencyOptions = !currency || CURRENCIES.includes(currency) ? CURRENCIES : [currency, ...CURRENCIES];
  const swatch = accent || DEFAULT_ACCENT;

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    setErr(null);
    const { ok, error } = await api("/v1/orgs/current", {
      method: "PATCH",
      body: JSON.stringify({
        name,
        accent_color: accent,
        timezone,
        fiscal_year_start_month: fiscalMonth,
        currency,
        alert_webhook_url: webhook.trim(),
      }),
    });
    setBusy(false);
    if (ok) {
      setMsg("Saved.");
      router.refresh();
    } else {
      setErr(error);
    }
  }

  async function onPickLogo() {
    fileRef.current?.click();
  }

  async function onLogoChange(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (file.size > 4 * 1024 * 1024) {
      setErr("Image must be 4 MB or smaller.");
      return;
    }
    setLogoBusy(true);
    setErr(null);
    setMsg(null);
    const fd = new FormData();
    fd.append("file", file);
    let res: Response;
    try {
      res = await fetch("/api/bff/v1/orgs/current/logo", { method: "POST", body: fd });
    } catch {
      setLogoBusy(false);
      setErr(NETWORK_ERROR_MESSAGE);
      return;
    }
    setLogoBusy(false);
    if (res.ok) {
      const data = (await res.json()) as { logo_url?: string };
      if (data.logo_url) setLogoUrl(`/api/bff${data.logo_url}`);
      setMsg("Logo updated.");
      router.refresh();
    } else {
      let m = friendlyStatusMessage(res.status);
      try {
        const d = (await res.json()) as { error?: { message?: string } };
        if (d.error?.message) m = d.error.message;
      } catch {
        /* ignore */
      }
      setErr(m);
    }
  }

  async function removeLogo() {
    setLogoBusy(true);
    setErr(null);
    setMsg(null);
    const { ok, error } = await api("/v1/orgs/current/logo", { method: "DELETE" });
    setLogoBusy(false);
    if (ok) {
      setLogoUrl("");
      setMsg("Logo removed.");
      router.refresh();
    } else {
      setErr(error);
    }
  }

  const total = Object.values(org.role_counts ?? {}).reduce((a, b) => a + b, 0);

  return (
    <div className="profile-grid">
      {/* --- Identity & branding --- */}
      <form className="card" onSubmit={save}>
        <div className="card-head">
          <div>
            <h2 className="card-title">Identity &amp; branding</h2>
            <p className="card-sub">Your organization&apos;s name and brand, shown in the app and in emails.</p>
          </div>
        </div>

        <div className="avatar-row">
          {logoUrl ? (
            // eslint-disable-next-line @next/next/no-img-element
            <img className="avatar-lg" src={logoUrl} alt="Organization logo" style={{ objectFit: "contain", background: "#fff" }} />
          ) : (
            <span className="avatar-lg avatar-fallback" style={{ background: swatch, color: "#1a0f07" }}>
              {(name.trim()[0] ?? "O").toUpperCase()}
            </span>
          )}
          <div className="avatar-actions">
            <div className="avatar-buttons">
              <button type="button" className="btn" onClick={onPickLogo} disabled={!canManage || logoBusy}>
                {logoBusy ? "Uploading…" : "Upload logo"}
              </button>
              <button type="button" className="link-btn" onClick={removeLogo} disabled={!canManage || logoBusy || !logoUrl}>
                Remove
              </button>
            </div>
            <p className="muted avatar-hint">JPG, PNG, or WebP up to 4 MB. Square works best.</p>
          </div>
          <input ref={fileRef} type="file" accept="image/jpeg,image/png,image/webp" hidden onChange={onLogoChange} />
        </div>

        <div className="pf-grid">
          <div className="field">
            <label htmlFor="orgName">Organization name</label>
            <input id="orgName" className="input" value={name} onChange={(e) => setName(e.target.value)} disabled={!canManage} required />
          </div>
          <div className="field">
            <label>Slug</label>
            <code className="muted">{org.slug}</code>
          </div>
          <div className="field">
            <label htmlFor="accent">Accent color</label>
            <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
              <input
                id="accent"
                type="color"
                value={swatch}
                onChange={(e) => setAccent(e.target.value)}
                disabled={!canManage}
                style={{ width: 44, height: 38, padding: 2, borderRadius: 8, background: "transparent", border: "1px solid var(--border, #1e252d)" }}
                aria-label="Accent color"
              />
              <input
                className="input mono"
                value={accent}
                placeholder={DEFAULT_ACCENT}
                onChange={(e) => setAccent(e.target.value)}
                disabled={!canManage}
                style={{ flex: 1 }}
              />
            </div>
          </div>
        </div>

        {err && <p className="error">{err}</p>}
        {msg && <p className="ok">{msg}</p>}

        <div className="card-foot">
          <span className="mono muted">Tenant: {org.slug}</span>
          {canManage ? (
            <button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Saving…" : "Save changes"}
            </button>
          ) : (
            <span className="muted">Only administrators can change organization settings.</span>
          )}
        </div>
      </form>

      {/* --- Defaults --- */}
      <div className="card">
        <div className="card-head">
          <div>
            <h2 className="card-title">Workspace defaults</h2>
            <p className="card-sub">Applied when formatting metrics, forecasts, and reports.</p>
          </div>
        </div>
        <div className="pf-grid">
          <div className="field">
            <label htmlFor="org-tz">Timezone</label>
            <select id="org-tz" className="input" value={timezone} onChange={(e) => setTimezone(e.target.value)} disabled={!canManage}>
              {tzOptions.map((tz) => (
                <option key={tz} value={tz}>{tz}</option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor="org-fy">Fiscal year starts</label>
            <select id="org-fy" className="input" value={fiscalMonth} onChange={(e) => setFiscalMonth(Number(e.target.value))} disabled={!canManage}>
              {MONTHS.map((m, i) => (
                <option key={m} value={i + 1}>{m}</option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor="org-ccy">Reporting currency</label>
            <select id="org-ccy" className="input" value={currency} onChange={(e) => setCurrency(e.target.value)} disabled={!canManage}>
              <option value="">— none —</option>
              {currencyOptions.map((c) => (
                <option key={c} value={c}>{c}</option>
              ))}
            </select>
          </div>
        </div>
        <p className="muted" style={{ fontSize: 12, marginTop: 4 }}>
          Changes save with the Identity &amp; branding form above.
        </p>
      </div>

      {/* --- Alert notifications --- */}
      <div className="card">
        <div className="card-head">
          <div>
            <h2 className="card-title">Alert notifications</h2>
            <p className="card-sub">Where KPI alert breaches are sent. Each alert also emails its own recipients.</p>
          </div>
        </div>
        <div className="field">
          <label htmlFor="org-webhook">Slack / Teams incoming webhook</label>
          <input
            id="org-webhook"
            className="input mono"
            type="url"
            inputMode="url"
            value={webhook}
            placeholder="https://hooks.slack.com/services/…"
            onChange={(e) => setWebhook(e.target.value)}
            disabled={!canManage}
          />
          <p className="muted" style={{ fontSize: 12, marginTop: 4 }}>
            Optional. When a threshold alert breaches, a message is posted here (best-effort, https only). Saves with the form above.
          </p>
        </div>
      </div>

      {/* --- Members summary --- */}
      <div className="card">
        <div className="card-head">
          <div>
            <h2 className="card-title">Members</h2>
            <p className="card-sub">{total} member{total === 1 ? "" : "s"} across this organization.</p>
          </div>
          <Link className="btn" href="/admin/members">Manage members</Link>
        </div>
        <div className="pf-grid">
          {(["admin", "analyst", "viewer"] as const).map((role) => (
            <div className="field" key={role}>
              <label>{ROLE_LABELS[role]}</label>
              <span style={{ fontSize: 24, fontWeight: 700 }}>{org.role_counts?.[role] ?? 0}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
