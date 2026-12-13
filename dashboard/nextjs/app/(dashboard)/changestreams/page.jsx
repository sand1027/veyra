import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import ChangeStreamsView from "@/components/ChangeStreamsView";

/** /changestreams: Change Streams, per docs/FRONTEND_DESIGN.md §3.6. */
export default async function ChangeStreamsPage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Change Streams</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <ChangeStreamsView database={session.database} />
    </div>
  );
}
