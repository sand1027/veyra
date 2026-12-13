import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import ReplicationView from "@/components/ReplicationView";

/** /replication: per docs/FRONTEND_DESIGN.md §3.7. */
export default async function ReplicationPage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Replication</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <ReplicationView database={session.database} />
    </div>
  );
}
