import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import QueryExplorer from "@/components/QueryExplorer";

/** /query: Query Explorer, per docs/FRONTEND_DESIGN.md §3.4. */
export default async function QueryPage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Query Explorer</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <QueryExplorer database={session.database} />
    </div>
  );
}
