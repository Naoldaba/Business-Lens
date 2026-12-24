"use client";

import { useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { api, friendlyStatusMessage, NETWORK_ERROR_MESSAGE } from "@/lib/client";
import type { Me } from "@/lib/api";
import PasswordInput from "@/components/PasswordInput";

// A modest curated timezone list; the stored value is a free string, so a user's
// current value is injected if it isn't already present.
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

function roleLabel(role?: string): string {
  switch (role) {
    case "admin":
      return "Admin · Owner";
    case "analyst":
      return "Analyst";
    case "viewer":
      return "Viewer";
    default:
      return "Member";
  }
}

function initials(name: string, email: string): string {
  const base = name.trim() || email;
  const parts = base.split(/[\s@._-]+/).filter(Boolean);
  return (parts[0]?.[0] ?? "?").concat(parts[1]?.[0] ?? "").toUpperCase();
}

function lastChangedLabel(iso: string): string {
  const t = new Date(iso).getTime();
  if (!Number.isFinite(t) || t <= 0) return "Password set at signup";
  const days = Math.floor((Date.now() - t) / 86_400_000);
  if (days <= 0) return "Last changed today";
  if (days === 1) return "Last changed yesterday";
  return `Last changed ${days}d ago`;
}

export default function ProfileClient({ me }: { me: Me }) {
  const router = useRouter();

  // --- Profile form state ---
  const [name, setName] = useState(me.user.name);
  const [jobTitle, setJobTitle] = useState(me.user.job_title);
  const [email, setEmail] = useState(me.user.email);
  const [timezone, setTimezone] = useState(me.user.timezone || "UTC");
  const [profileBusy, setProfileBusy] = useState(false);
  const [profileMsg, setProfileMsg] = useState<string | null>(null);
  const [profileErr, setProfileErr] = useState<string | null>(null);

  // --- Avatar state ---
  const fileRef = useRef<HTMLInputElement>(null);
  const [avatarUrl, setAvatarUrl] = useState(
    me.user.avatar_url ? `/api/bff${me.user.avatar_url}` : "",
  );
  const [avatarBusy, setAvatarBusy] = useState(false);

  // --- Password form state ---
  const [currentPw, setCurrentPw] = useState("");
  const [newPw, setNewPw] = useState("");
  const [confirmPw, setConfirmPw] = useState("");
  const [pwBusy, setPwBusy] = useState(false);
  const [pwMsg, setPwMsg] = useState<string | null>(null);
  const [pwErr, setPwErr] = useState<string | null>(null);

  const tzOptions = TIMEZONES.includes(timezone)
    ? TIMEZONES
    : [timezone, ...TIMEZONES];

  async function saveProfile(e: React.FormEvent) {
    e.preventDefault();
    setProfileBusy(true);
    setProfileMsg(null);
    setProfileErr(null);
    const { ok, error } = await api("/v1/me", {
      method: "PATCH",
      body: JSON.stringify({
        name,
        job_title: jobTitle,
        email,
        timezone,
      }),
    });
    setProfileBusy(false);
    if (ok) {
      setProfileMsg("Profile saved.");
      router.refresh();
    } else {
      setProfileErr(error);
    }
  }

  async function onPickPhoto() {
    fileRef.current?.click();
  }

  async function onFileChange(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = ""; // allow re-selecting the same file later
    if (!file) return;
    if (file.size > 4 * 1024 * 1024) {
      setProfileErr("Image must be 4 MB or smaller.");
      return;
    }
    setAvatarBusy(true);
    setProfileErr(null);
    setProfileMsg(null);
    const fd = new FormData();
    fd.append("file", file);
    // Raw fetch (not the JSON api helper) so the browser sets the multipart
    // boundary; the BFF proxy forwards the body and content-type intact.
    let res: Response;
    try {
      res = await fetch("/api/bff/v1/me/avatar", { method: "POST", body: fd });
    } catch {
      setAvatarBusy(false);
      setProfileErr(NETWORK_ERROR_MESSAGE);
      return;
    }
    setAvatarBusy(false);
    if (res.ok) {
      const data = (await res.json()) as { avatar_url?: string };
      if (data.avatar_url) setAvatarUrl(`/api/bff${data.avatar_url}`);
      setProfileMsg("Photo updated.");
      router.refresh();
    } else {
      let msg = friendlyStatusMessage(res.status);
      try {
        const d = (await res.json()) as { error?: { message?: string } };
        if (d.error?.message) msg = d.error.message;
      } catch {
        /* ignore */
      }
      setProfileErr(msg);
    }
  }

  async function resetAvatar() {
    setAvatarBusy(true);
    setProfileErr(null);
    setProfileMsg(null);
    const { ok, error } = await api("/v1/me/avatar", { method: "DELETE" });
    setAvatarBusy(false);
    if (ok) {
      setAvatarUrl("");
      setProfileMsg("Photo removed.");
      router.refresh();
    } else {
      setProfileErr(error);
    }
  }

  async function changePassword(e: React.FormEvent) {
    e.preventDefault();
    setPwMsg(null);
    setPwErr(null);
    if (newPw.length < 12) {
      setPwErr("New password must be at least 12 characters.");
      return;
    }
    if (newPw !== confirmPw) {
      setPwErr("New password and confirmation do not match.");
      return;
    }
    setPwBusy(true);
    const { ok, error } = await api("/v1/me/password", {
      method: "POST",
      body: JSON.stringify({ current_password: currentPw, new_password: newPw }),
    });
    setPwBusy(false);
    if (ok) {
      setPwMsg("Password updated.");
      setCurrentPw("");
      setNewPw("");
      setConfirmPw("");
      router.refresh();
    } else {
      setPwErr(error);
    }
  }

  return (
    <div className="profile-grid">
      {/* --- Profile & avatar --- */}
      <form className="card" onSubmit={saveProfile}>
        <div className="card-head">
          <div>
            <h2 className="card-title">Profile &amp; avatar</h2>
            <p className="card-sub">
              Visible in shared dashboards, metric approvals, and audit logs.
            </p>
          </div>
          <span className="badge badge-green">
            <span className="dot" /> {roleLabel(me.role)}
          </span>
        </div>

        <div className="avatar-row">
          {avatarUrl ? (
            // eslint-disable-next-line @next/next/no-img-element
            <img className="avatar-lg" src={avatarUrl} alt="Your avatar" />
          ) : (
            <span className="avatar-lg avatar-fallback">
              {initials(name, email)}
            </span>
          )}
          <div className="avatar-actions">
            <div className="avatar-buttons">
              <button
                type="button"
                className="btn"
                onClick={onPickPhoto}
                disabled={avatarBusy}
              >
                {avatarBusy ? "Uploading…" : "Update photo"}
              </button>
              <button
                type="button"
                className="link-btn"
                onClick={resetAvatar}
                disabled={avatarBusy || !avatarUrl}
              >
                Reset
              </button>
            </div>
            <p className="muted avatar-hint">
              JPG, PNG, or WebP up to 4 MB. Recommended 400×400 px.
            </p>
          </div>
          <input
            ref={fileRef}
            type="file"
            accept="image/jpeg,image/png,image/webp"
            hidden
            onChange={onFileChange}
          />
        </div>

        <div className="pf-grid">
          <div className="field">
            <label htmlFor="pf-name">Full name</label>
            <input
              id="pf-name"
              className="input"
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
            />
          </div>
          <div className="field">
            <label htmlFor="pf-title">Job title</label>
            <input
              id="pf-title"
              className="input"
              value={jobTitle}
              placeholder="e.g. VP Finance"
              onChange={(e) => setJobTitle(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="pf-email">Work email</label>
            <input
              id="pf-email"
              className="input"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              required
            />
          </div>
          <div className="field">
            <label htmlFor="pf-tz">Timezone</label>
            <select
              id="pf-tz"
              className="input"
              value={timezone}
              onChange={(e) => setTimezone(e.target.value)}
            >
              {tzOptions.map((tz) => (
                <option key={tz} value={tz}>
                  {tz}
                </option>
              ))}
            </select>
          </div>
        </div>

        {profileErr && <p className="error">{profileErr}</p>}
        {profileMsg && <p className="ok">{profileMsg}</p>}

        <div className="card-foot">
          <span className="mono muted">
            Tenant: {me.active_organization?.slug ?? "—"}
          </span>
          <button className="btn btn-primary" type="submit" disabled={profileBusy}>
            {profileBusy ? "Saving…" : "Save profile"}
          </button>
        </div>
      </form>

      {/* --- Change password --- */}
      <form className="card" onSubmit={changePassword}>
        <div className="card-head">
          <div>
            <h2 className="card-title">Change password</h2>
            <p className="card-sub">
              Use a strong, unique password of at least 12 characters.
            </p>
          </div>
        </div>

        <div className="field">
          <label htmlFor="pw-current">Current password</label>
          <PasswordInput
            id="pw-current"
            value={currentPw}
            onChange={setCurrentPw}
            autoComplete="current-password"
          />
        </div>
        <div className="field">
          <label htmlFor="pw-new">New password</label>
          <PasswordInput
            id="pw-new"
            value={newPw}
            onChange={setNewPw}
            autoComplete="new-password"
            placeholder="Minimum 12 characters"
            minLength={12}
          />
        </div>
        <div className="field">
          <label htmlFor="pw-confirm">Confirm new password</label>
          <PasswordInput
            id="pw-confirm"
            value={confirmPw}
            onChange={setConfirmPw}
            autoComplete="new-password"
            placeholder="Re-enter new password"
            minLength={12}
          />
        </div>

        {pwErr && <p className="error">{pwErr}</p>}
        {pwMsg && <p className="ok">{pwMsg}</p>}

        <div className="card-foot">
          <span className="muted">{lastChangedLabel(me.user.password_changed_at)}</span>
          <button className="btn btn-primary" type="submit" disabled={pwBusy}>
            {pwBusy ? "Updating…" : "Update password"}
          </button>
        </div>
      </form>
    </div>
  );
}
