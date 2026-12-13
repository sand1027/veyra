import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import PerformanceView from "@/components/PerformanceView";

/** /performance: per docs/FRONTEND_DESIGN.md §3.8. */
export default async function PerformancePage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Performance</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <PerformanceView database={session.database} />
    </div>
  );
}
