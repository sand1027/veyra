import { redirect } from "next/navigation";
import AppShell from "@/components/AppShell";
import { readSession } from "@/lib/session";

/**
 * Layout for every real dashboard page (the "(dashboard)" route group —
 * doesn't affect the URL path, just which pages get AppShell's sidebar
 * and which get a bare page, e.g. /login). Also the single
 * server-side enforcement point for "you must be logged in to see any
 * dashboard page": middleware.js does the same check for defense in
 * depth (so a stale client-side render can't flash protected content),
 * but this layout is what actually runs for every request, including
 * ones middleware's matcher might someday miss.
 */
export default async function DashboardLayout({ children }) {
  const session = await readSession();
  if (!session) {
    redirect("/login");
  }
  return <AppShell session={session}>{children}</AppShell>;
}
