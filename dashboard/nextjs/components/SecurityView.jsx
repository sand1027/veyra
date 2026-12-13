"use client";

import { useCallback, useEffect, useState } from "react";
import ErrorBanner from "@/components/ErrorBanner";
import EmptyState from "@/components/EmptyState";
import TypedConfirmAction from "@/components/TypedConfirmAction";

const ROLES = ["DBAdmin", "ReadWrite", "ReadOnly"];

/**
 * SecurityView, per docs/FRONTEND_DESIGN.md §3.9. Of that section's
 * four sub-sections:
 *
 * - "Users (data-plane credentials) and Roles" is real: backed by the
 *   new GET/POST /admin/v1/databases/{db}/users and
 *   PATCH/DELETE .../users/{username} endpoints
 *   (internal/server/admin_http_users.go), which reuse
 *   auth.CreateUser/DeleteUser/RotatePassword/ListUsers — all four
 *   already existed for the gRPC Authenticate path, only the HTTP
 *   exposure and ListUsers itself were new.
 * - "Access policies" (effective RBAC grants) is rendered as a static
 *   reference table of what each role can do, sourced from
 *   internal/auth/roles.go's own documented semantics — real,
 *   documented behavior, not live per-member data (there is no
 *   project-member system in this self-hosted-scope implementation).
 * - "Credentials: reveal-once/regenerate" (API keys) and "IP
 *   allowlisting" both describe control-plane/cloud concepts
 *   (docs/FRONTEND_DESIGN.md's cloud design doc §2) that this
 *   self-hosted implementation has no backend for at all — no API key
 *   concept, no allowlist store. Both are labeled "not yet available"
 *   rather than faked.
 *
 * The currently signed-in user cannot delete or reset their own
 * account from this view (the delete/reset controls are simply not
 * rendered for that row) — a client-side safeguard against an
 * accidental self-lockout; the backend itself does not enforce this.
 */
export default function SecurityView({ database, currentUsername }) {
  const [state, setState] = useState({ phase: "loading", users: [], error: null });
  const [form, setForm] = useState({ username: "", password: "", role: "ReadOnly" });
  const [creating, setCreating] = useState(false);
  const [resetTarget, setResetTarget] = useState(null);
  const [resetPassword, setResetPassword] = useState("");
  const [resetPending, setResetPending] = useState(false);
  const [deletingUsername, setDeletingUsername] = useState(null);

  const load = useCallback(async () => {
    setState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch(`/api/databases/${database}/users`, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setState({ phase: "loaded", users: body.users || [], error: null });
    } catch (err) {
      setState({ phase: "error", users: [], error: err });
    }
  }, [database]);

  useEffect(() => {
    load();
  }, [load]);

  async function handleCreate(e) {
    e.preventDefault();
    if (!form.username.trim() || !form.password) return;
    setCreating(true);
    try {
      const res = await fetch(`/api/databases/${database}/users`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: form.username.trim(), password: form.password, role: form.role }),
      });
      if (!res.ok) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      setForm({ username: "", password: "", role: "ReadOnly" });
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setCreating(false);
    }
  }

  async function handleResetPassword(username) {
    if (!resetPassword) return;
    setResetPending(true);
    try {
      const res = await fetch(`/api/databases/${database}/users/${encodeURIComponent(username)}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: resetPassword }),
      });
      if (!res.ok && res.status !== 204) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      setResetTarget(null);
      setResetPassword("");
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setResetPending(false);
    }
  }

  async function handleDelete(username) {
    setDeletingUsername(username);
    try {
      const res = await fetch(`/api/databases/${database}/users/${encodeURIComponent(username)}`, { method: "DELETE" });
      if (!res.ok && res.status !== 204) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      await load();
    } catch (err) {
      setState((s) => ({ ...s, error: err }));
    } finally {
      setDeletingUsername(null);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      {state.error ? <ErrorBanner code={state.error.code} message={state.error.message} onRetry={load} /> : null}

      <section className="flex flex-col gap-3">
        <h2 className="text-sm font-semibold text-foreground">Users</h2>
        <form onSubmit={handleCreate} className="flex flex-wrap items-center gap-2 rounded-md border border-border p-3">
          <input
            aria-label="Username"
            placeholder="Username"
            value={form.username}
            onChange={(e) => setForm((f) => ({ ...f, username: e.target.value }))}
            className="w-40 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none focus:border-primary"
          />
          <input
            aria-label="Password"
            type="password"
            placeholder="Password"
            value={form.password}
            onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
            className="w-40 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none focus:border-primary"
          />
          <select
            aria-label="Role"
            value={form.role}
            onChange={(e) => setForm((f) => ({ ...f, role: e.target.value }))}
            className="rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground"
          >
            {ROLES.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
          <button
            type="submit"
            disabled={creating}
            className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {creating ? "Creating…" : "Create user"}
          </button>
        </form>

        {state.phase === "loading" ? (
          <div className="flex flex-col gap-2" role="status" aria-label="Loading users">
            {[0, 1].map((i) => (
              <div key={i} className="h-9 animate-pulse rounded-md bg-muted" />
            ))}
          </div>
        ) : state.users.length === 0 ? (
          <EmptyState title="No users yet" description="Create your first user above." />
        ) : (
          <table className="w-full table-fixed border-collapse text-sm">
            <thead>
              <tr className="border-b border-border text-left text-xs text-muted-foreground">
                <th className="py-1.5 font-medium">Username</th>
                <th className="py-1.5 font-medium">Role</th>
                <th className="py-1.5 font-medium" />
              </tr>
            </thead>
            <tbody>
              {state.users.map((u) => {
                const isSelf = u.username === currentUsername;
                return (
                  <tr key={u.username} className="border-b border-border last:border-0">
                    <td className="py-1.5 font-mono text-xs text-foreground">
                      {u.username}
                      {isSelf ? <span className="ml-1.5 text-muted-foreground">(you)</span> : null}
                    </td>
                    <td className="py-1.5 text-xs text-muted-foreground">{u.role}</td>
                    <td className="py-1.5 text-right">
                      {isSelf ? null : resetTarget === u.username ? (
                        <div className="flex items-center justify-end gap-1.5">
                          <input
                            autoFocus
                            type="password"
                            aria-label={`New password for ${u.username}`}
                            placeholder="New password"
                            value={resetPassword}
                            onChange={(e) => setResetPassword(e.target.value)}
                            className="w-32 rounded border border-border bg-background px-1.5 py-0.5 text-xs text-foreground outline-none focus:border-primary"
                          />
                          <button
                            type="button"
                            disabled={!resetPassword || resetPending}
                            onClick={() => handleResetPassword(u.username)}
                            className="rounded bg-primary px-2 py-1 text-xs font-medium text-primary-foreground disabled:opacity-40"
                          >
                            Save
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setResetTarget(null);
                              setResetPassword("");
                            }}
                            className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-muted"
                          >
                            Cancel
                          </button>
                        </div>
                      ) : (
                        <div className="flex items-center justify-end gap-1.5">
                          <button
                            type="button"
                            onClick={() => setResetTarget(u.username)}
                            className="rounded px-2 py-1 text-xs text-foreground hover:bg-muted"
                          >
                            Reset password
                          </button>
                          <TypedConfirmAction
                            resourceName={u.username}
                            onConfirm={() => handleDelete(u.username)}
                            pending={deletingUsername === u.username}
                          />
                        </div>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-semibold text-foreground">Access policies</h2>
        <table className="w-full table-fixed border-collapse text-sm">
          <thead>
            <tr className="border-b border-border text-left text-xs text-muted-foreground">
              <th className="py-1.5 font-medium">Role</th>
              <th className="py-1.5 font-medium">Grants</th>
            </tr>
          </thead>
          <tbody>
            <tr className="border-b border-border">
              <td className="py-1.5 font-mono text-xs text-foreground">DBAdmin</td>
              <td className="py-1.5 text-xs text-muted-foreground">
                Schema/index/user management and every administrative operation, plus ordinary read/write.
              </td>
            </tr>
            <tr className="border-b border-border">
              <td className="py-1.5 font-mono text-xs text-foreground">ReadWrite</td>
              <td className="py-1.5 text-xs text-muted-foreground">Ordinary CRUD data-plane operations, not administrative ones.</td>
            </tr>
            <tr>
              <td className="py-1.5 font-mono text-xs text-foreground">ReadOnly</td>
              <td className="py-1.5 text-xs text-muted-foreground">Read-only access to documents.</td>
            </tr>
          </tbody>
        </table>
      </section>

      <div className="flex flex-col gap-3 rounded-md border border-dashed border-border p-4 text-xs text-muted-foreground">
        <div>
          <p className="font-medium text-foreground">API keys</p>
          <p>Not yet available — this self-hosted instance has no API key concept; only per-database username/password credentials exist today.</p>
        </div>
        <div>
          <p className="font-medium text-foreground">IP allowlisting</p>
          <p>Not yet available — there is no allowlist store or enforcement in the server today.</p>
        </div>
      </div>
    </div>
  );
}
