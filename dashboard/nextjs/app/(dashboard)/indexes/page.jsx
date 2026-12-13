import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import IndexesView from "@/components/IndexesView";

/** /indexes: per docs/FRONTEND_DESIGN.md §3.5. */
export default async function IndexesPage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Indexes</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <IndexesView database={session.database} />
    </div>
  );
}
