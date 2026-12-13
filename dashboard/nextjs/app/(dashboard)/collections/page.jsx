import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import CollectionsView from "@/components/CollectionsView";

/**
 * /collections: collection browser + create/delete, per
 * docs/FRONTEND_DESIGN.md §3.3. The session's own database is used
 * directly (sessions are per-database, see lib/session.js) — there is
 * no database switcher in this self-hosted-scope dashboard.
 */
export default async function CollectionsPage() {
  const session = await readSession();
  if (!session) redirect("/login"); // defense in depth; the (dashboard) layout already checks this

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Collections</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <CollectionsView database={session.database} />
    </div>
  );
}
