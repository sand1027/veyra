import { redirect } from "next/navigation";
import { readSession } from "@/lib/session";
import SettingsView from "@/components/SettingsView";

/** /settings: per docs/FRONTEND_DESIGN.md §3.11. */
export default async function SettingsPage() {
  const session = await readSession();
  if (!session) redirect("/login");

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-lg font-semibold text-foreground">Settings</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <SettingsView />
    </div>
  );
}
