import { redirect } from "next/navigation";
import Link from "next/link";
import { readSession } from "@/lib/session";
import DocumentExplorer from "@/components/DocumentExplorer";

/**
 * /collections/[name]: Document Explorer, per
 * docs/FRONTEND_DESIGN.md §3.3.
 */
export default async function CollectionDetailPage({ params }) {
  const session = await readSession();
  if (!session) redirect("/login");
  const { name } = await params;

  return (
    <div className="flex flex-col gap-6">
      <div>
        <Link href="/collections" className="text-xs text-muted-foreground hover:underline">
          ← Collections
        </Link>
        <h1 className="mt-1 font-mono text-lg font-semibold text-foreground">{name}</h1>
        <p className="text-sm text-muted-foreground">Database: {session.database}</p>
      </div>
      <DocumentExplorer database={session.database} collection={name} />
    </div>
  );
}
