"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { LogOut } from "lucide-react";

/**
 * LogoutButton calls this app's own /api/logout (which revokes the
 * backend session token and clears the cookie) then sends the user
 * back to /login. A client component because it needs an onClick
 * handler and router navigation; everything it talks to is still this
 * app's own API, never the backend directly.
 */
export default function LogoutButton() {
  const router = useRouter();
  const [loggingOut, setLoggingOut] = useState(false);

  async function handleLogout() {
    setLoggingOut(true);
    try {
      await fetch("/api/logout", { method: "POST" });
    } catch {
      // Best-effort: still navigate to /login below even if this
      // app's own /api/logout couldn't be reached at all.
    } finally {
      router.push("/login");
      router.refresh();
    }
  }

  return (
    <button
      type="button"
      onClick={handleLogout}
      disabled={loggingOut}
      title="Sign out"
      aria-label="Sign out"
      className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50"
    >
      <LogOut className="h-3.5 w-3.5" aria-hidden="true" />
    </button>
  );
}
