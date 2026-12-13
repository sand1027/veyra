import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import SecurityView from "@/components/SecurityView";

/** /security: per docs/FRONTEND_DESIGN.md §3.9. */
export default async function SecurityPage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Security</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <SecurityView database={session.database} currentUsername={session.username} />
    </div>
  );
}
