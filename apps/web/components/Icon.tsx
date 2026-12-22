import type { JSX } from "react";

export type IconName =
  | "analyst"
  | "dashboard"
  | "data"
  | "metric"
  | "saved"
  | "insight"
  | "forecast"
  | "agent"
  | "report"
  | "members"
  | "roles"
  | "alerts"
  | "audit"
  | "org"
  | "action"
  | "governance";

const paths: Record<IconName, JSX.Element> = {
  analyst: <path d="M2 12h3l2-6 3 12 2.5-9L17 12h5" />,
  dashboard: (
    <>
      <rect x="2.5" y="2.5" width="8" height="8" rx="1.5" />
      <rect x="13.5" y="2.5" width="8" height="5" rx="1.5" />
      <rect x="13.5" y="10.5" width="8" height="11" rx="1.5" />
      <rect x="2.5" y="13.5" width="8" height="8" rx="1.5" />
    </>
  ),
  data: (
    <>
      <ellipse cx="12" cy="5" rx="8" ry="3" />
      <path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5" />
      <path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />
    </>
  ),
  metric: (
    <>
      <path d="M3 3h8l10 10-8 8L3 11V3z" />
      <circle cx="7.5" cy="7.5" r="1.5" />
    </>
  ),
  saved: <path d="M6 3h12v18l-6-4-6 4V3z" />,
  insight: (
    <>
      <path d="M12 3a6 6 0 0 0-3.5 10.9c.6.4 1 1.1 1 1.8v.3h5v-.3c0-.7.4-1.4 1-1.8A6 6 0 0 0 12 3z" />
      <path d="M9.5 20h5M10 22h4" />
    </>
  ),
  forecast: (
    <>
      <path d="M3 17l5-5 3 3 4-6" />
      <path d="M15 9h3v3" />
      <path d="M3 21h18" />
      <path d="M18 17l2 2M20 17l-2 2" />
    </>
  ),
  agent: (
    <>
      <rect x="5" y="8" width="14" height="10" rx="2.5" />
      <path d="M12 8V4M9 4h6" />
      <circle cx="9.5" cy="13" r="1" />
      <circle cx="14.5" cy="13" r="1" />
      <path d="M3 12v3M21 12v3" />
    </>
  ),
  report: (
    <>
      <path d="M6 3h8l4 4v14H6z" />
      <path d="M14 3v4h4" />
      <path d="M9 13v4M12 11v6M15 14v3" />
    </>
  ),
  members: (
    <>
      <circle cx="9" cy="8" r="3.5" />
      <path d="M2.5 20a6.5 6.5 0 0 1 13 0" />
      <path d="M16 5a3.5 3.5 0 0 1 0 7" />
      <path d="M17 14.5a6.5 6.5 0 0 1 4.5 5.5" />
    </>
  ),
  roles: <path d="M12 2l8 3v6c0 5-3.5 8.5-8 11-4.5-2.5-8-6-8-11V5l8-3z" />,
  alerts: (
    <>
      <path d="M6 9a6 6 0 0 1 12 0c0 6 2 7 2 7H4s2-1 2-7z" />
      <path d="M10 20a2 2 0 0 0 4 0" />
    </>
  ),
  audit: (
    <>
      <path d="M5 3h10l4 4v14H5z" />
      <path d="M15 3v4h4" />
      <path d="M8 12h8M8 16h8M8 8h3" />
    </>
  ),
  org: (
    <>
      <rect x="3.5" y="3.5" width="17" height="17" rx="2" />
      <path d="M8 8h2M8 12h2M8 16h2M14 8h2M14 12h2M14 16h2" />
    </>
  ),
  action: (
    <>
      <path d="M13 2L4 14h6l-1 8 9-12h-6l1-8z" />
    </>
  ),
  governance: (
    <>
      <path d="M12 2l8 3v6c0 5-3.5 8.5-8 11-4.5-2.5-8-6-8-11V5l8-3z" />
      <path d="M9 12l2 2 4-4" />
    </>
  ),
};

export default function Icon({ name }: { name: IconName }) {
  return (
    <svg
      className="nav-icon"
      viewBox="0 0 24 24"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {paths[name]}
    </svg>
  );
}
