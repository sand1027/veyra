import Link from "next/link";
import { Database } from "lucide-react";
import LogoutButton from "@/components/LogoutButton";

/**
 * AppShell is the dashboard's persistent layout: top bar + sidebar
 * navigation, per docs/FRONTEND_DESIGN.md §2. Only "Overview" is a real
 * page at this milestone; the remaining sections are listed but marked
 * "Coming soon" rather than linking to a page with fabricated content —
 * each is enabled as the milestone that implements its backend lands
 * (Collections/Query Explorer/Indexes with Milestones 4-6, Change
 * Streams with Milestone 10, Replication's topology/health view with
 * Milestone 11, Performance's storage/connection metrics with
 * Milestone 9, and Security's user/role management with Milestone 13;
 * Settings remains "Coming soon" pending its own Milestone 13 wiring.
 */
const NAV_SECTIONS = [
  { href: "/", label: "Overview", enabled: true },
  { href: "/collections", label: "Collections", enabled: true },
  { href: "/query", label: "Query Explorer", enabled: true },
  { href: "/indexes", label: "Indexes", enabled: true },
  { href: "/aggregation", label: "Aggregation", enabled: true },
  { href: "/changestreams", label: "Change Streams", enabled: true },
  { href: "/replication", label: "Replication", enabled: true },
  { href: "/performance", label: "Performance", enabled: true },
  { href: "/security", label: "Security", enabled: true },
  { href: "/settings", label: "Settings", enabled: false },
];

export default function AppShell({ children, session }) {
  return (
    <div className="flex min-h-screen">
      <aside className="flex w-60 shrink-0 flex-col border-r border-border bg-card">
        <div className="flex items-center gap-2 border-b border-border px-4 py-4">
          <Database className="h-5 w-5 text-primary" aria-hidden="true" />
          <span className="font-mono text-sm font-semibold tracking-tight">Veyra Console</span>
        </div>
        <nav className="flex flex-1 flex-col gap-0.5 p-2">
          {NAV_SECTIONS.map((item) =>
            item.enabled ? (
              <Link
                key={item.href}
                href={item.href}
                className="rounded-md px-3 py-2 text-sm text-foreground hover:bg-muted"
              >
                {item.label}
              </Link>
            ) : (
              <div
                key={item.href}
                className="flex items-center justify-between rounded-md px-3 py-2 text-sm text-muted-foreground"
                title={`${item.label} is implemented in a later milestone`}
              >
                <span>{item.label}</span>
                <span className="rounded border border-border px-1.5 py-0.5 text-[10px] uppercase tracking-wide">
                  soon
                </span>
              </div>
            ),
          )}
        </nav>
        <div className="flex flex-col gap-2 border-t border-border p-3 text-[11px] text-muted-foreground">
          {session ? (
            <div className="flex items-center justify-between gap-2">
              <span className="truncate" title={`${session.username} on ${session.database}`}>
                <span className="font-mono text-foreground">{session.username}</span> · {session.database}
              </span>
              <LogoutButton />
            </div>
          ) : (
            "Local development instance"
          )}
        </div>
      </aside>
      <div className="flex flex-1 flex-col">
        <header className="flex h-14 items-center justify-between border-b border-border px-6">
          <span className="text-sm font-medium text-foreground">Overview</span>
        </header>
        <main className="flex-1 p-6">{children}</main>
      </div>
    </div>
  );
}
