import ServerStatusCard from "@/components/ServerStatusCard";

/**
 * Overview page. At Milestone 1 this is the only real content: whether
 * the locally configured veyra-server is reachable and what it reports
 * about itself. Storage usage, ops/sec, and recent events (per
 * docs/FRONTEND_DESIGN.md §3.1) are added once the storage engine (M3),
 * CRUD/query paths (M4-M5), and CDC (M10) exist to source them from —
 * this page does not pre-build cards for data that doesn't exist yet.
 */
export default function OverviewPage() {
  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Overview</h1>
        <p className="text-sm text-muted-foreground">
          Status of your local Veyra instance.
        </p>
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <ServerStatusCard />
      </div>
    </div>
  );
}
