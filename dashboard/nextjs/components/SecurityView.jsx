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
 * - "Credentials: reveal-once/regenerate" (API keys) is real too:
 *   backed by GET/POST /admin/v1/databases/{db}/apikeys and
 *   DELETE .../apikeys/{id} (internal/server/admin_http_apikeys.go,
 *   internal/auth/apikeys.go). A key's token is shown exactly once,
 *   right after creation, and never again — this view never refetches
 *   or displays it afterward, matching what the backend itself can
 *   return (only a hash is ever stored). Today a key authenticates
 *   only against this same admin HTTP API (what this dashboard uses),
 *   not yet the gRPC data-plane SDK path — stated explicitly in the
 *   form below rather than implied to work everywhere.
 * - "IP allowlisting" is real: backed by
 *   GET/PUT /admin/v1/databases/{db}/security/allowlist
 *   (internal/server/admin_http_security.go,
 *   internal/auth/allowlist.go). Saving a list that would exclude the
 *   signed-in user's own current address is rejected with a specific
 *   error unless they explicitly confirm "save anyway" (the design
 *   doc's "will this lock me out" warning) — and confirming really
 *   does lock that client out afterward, the same as a real firewall
 *   rule would, since enforcement applies to every admin route
 *   including this one.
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

  const [keysState, setKeysState] = useState({ phase: "loading", keys: [], error: null });
  const [keyForm, setKeyForm] = useState({ label: "", role: "ReadOnly" });
  const [creatingKey, setCreatingKey] = useState(false);
  const [revealedKey, setRevealedKey] = useState(null); // { id, token } — shown once, then dropped
  const [revokingKeyId, setRevokingKeyId] = useState(null);

  const loadKeys = useCallback(async () => {
    setKeysState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch(`/api/databases/${database}/apikeys`, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setKeysState({ phase: "loaded", keys: body.keys || [], error: null });
    } catch (err) {
      setKeysState({ phase: "error", keys: [], error: err });
    }
  }, [database]);

  useEffect(() => {
    loadKeys();
  }, [loadKeys]);

  async function handleCreateKey(e) {
    e.preventDefault();
    if (!keyForm.label.trim()) return;
    setCreatingKey(true);
    try {
      const res = await fetch(`/api/databases/${database}/apikeys`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ label: keyForm.label.trim(), role: keyForm.role }),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setRevealedKey({ id: body.id, token: body.token });
      setKeyForm({ label: "", role: "ReadOnly" });
      await loadKeys();
    } catch (err) {
      setKeysState((s) => ({ ...s, error: err }));
    } finally {
      setCreatingKey(false);
    }
  }

  async function handleRevokeKey(id) {
    setRevokingKeyId(id);
    try {
      const res = await fetch(`/api/databases/${database}/apikeys/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!res.ok && res.status !== 204) {
        const body = await res.json().catch(() => null);
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      if (revealedKey?.id === id) setRevealedKey(null);
      await loadKeys();
    } catch (err) {
      setKeysState((s) => ({ ...s, error: err }));
    } finally {
      setRevokingKeyId(null);
    }
  }

  const [allowlistState, setAllowlistState] = useState({ phase: "loading", saved: [], error: null });
  const [draft, setDraft] = useState([]);
  const [newEntry, setNewEntry] = useState({ cidr: "", label: "" });
  const [savingAllowlist, setSavingAllowlist] = useState(false);
  const [lockoutWarning, setLockoutWarning] = useState(null);

  const loadAllowlist = useCallback(async () => {
    setAllowlistState((s) => ({ ...s, phase: "loading", error: null }));
    try {
      const res = await fetch(`/api/databases/${database}/security/allowlist`, { cache: "no-store" });
      const body = await res.json();
      if (!res.ok) throw body?.error || { message: `request failed with status ${res.status}` };
      setAllowlistState({ phase: "loaded", saved: body.entries || [], error: null });
      setDraft(body.entries || []);
    } catch (err) {
      setAllowlistState({ phase: "error", saved: [], error: err });
    }
  }, [database]);

  useEffect(() => {
    loadAllowlist();
  }, [loadAllowlist]);

  function handleAddDraftEntry(e) {
    e.preventDefault();
    if (!newEntry.cidr.trim()) return;
    setDraft((d) => [...d, { cidr: newEntry.cidr.trim(), label: newEntry.label.trim() }]);
    setNewEntry({ cidr: "", label: "" });
  }

  function handleRemoveDraftEntry(i) {
    setDraft((d) => d.filter((_, idx) => idx !== i));
  }

  async function handleSaveAllowlist(force) {
    setSavingAllowlist(true);
    setLockoutWarning(null);
    try {
      const res = await fetch(`/api/databases/${database}/security/allowlist`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ entries: draft, force }),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) {
        if (body?.error?.code === "would_lock_out") {
          setLockoutWarning(body.error.message);
          return;
        }
        throw body?.error || { message: `request failed with status ${res.status}` };
      }
      setAllowlistState({ phase: "loaded", saved: body.entries || [], error: null });
      setDraft(body.entries || []);
    } catch (err) {
      setAllowlistState((s) => ({ ...s, error: err }));
    } finally {
      setSavingAllowlist(false);
    }
  }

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

      <section className="flex flex-col gap-3">
        <div>
          <h2 className="text-sm font-semibold text-foreground">API keys</h2>
          <p className="text-xs text-muted-foreground">
            A long-lived bearer credential for scripts or the CLI. Works against this admin API today (what this
            dashboard itself uses); not yet accepted by the gRPC data-plane SDK path.
          </p>
        </div>

        {revealedKey ? (
          <div className="flex flex-col gap-2 rounded-md border border-primary/40 bg-primary/5 p-3 text-xs">
            <p className="font-medium text-foreground">
              Copy this token now — it will not be shown again.
            </p>
            <div className="flex items-center gap-2">
              <code className="flex-1 overflow-x-auto rounded border border-border bg-background px-2 py-1 font-mono text-foreground">
                {revealedKey.token}
              </code>
              <button
                type="button"
                onClick={() => navigator.clipboard?.writeText(revealedKey.token)}
                className="rounded border border-border px-2 py-1 text-xs text-foreground hover:bg-muted"
              >
                Copy
              </button>
              <button
                type="button"
                onClick={() => setRevealedKey(null)}
                className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-muted"
              >
                Dismiss
              </button>
            </div>
          </div>
        ) : null}

        {keysState.error ? (
          <ErrorBanner code={keysState.error.code} message={keysState.error.message} onRetry={loadKeys} />
        ) : null}

        <form onSubmit={handleCreateKey} className="flex flex-wrap items-center gap-2 rounded-md border border-border p-3">
          <input
            aria-label="Key label"
            placeholder="Label (e.g. ci-script)"
            value={keyForm.label}
            onChange={(e) => setKeyForm((f) => ({ ...f, label: e.target.value }))}
            className="w-48 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none focus:border-primary"
          />
          <select
            aria-label="Key role"
            value={keyForm.role}
            onChange={(e) => setKeyForm((f) => ({ ...f, role: e.target.value }))}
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
            disabled={creatingKey}
            className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {creatingKey ? "Creating…" : "Create API key"}
          </button>
        </form>

        {keysState.phase === "loading" ? (
          <div className="flex flex-col gap-2" role="status" aria-label="Loading API keys">
            {[0, 1].map((i) => (
              <div key={i} className="h-9 animate-pulse rounded-md bg-muted" />
            ))}
          </div>
        ) : keysState.keys.length === 0 ? (
          <EmptyState title="No API keys yet" description="Create your first API key above." />
        ) : (
          <table className="w-full table-fixed border-collapse text-sm">
            <thead>
              <tr className="border-b border-border text-left text-xs text-muted-foreground">
                <th className="py-1.5 font-medium">Label</th>
                <th className="py-1.5 font-medium">Role</th>
                <th className="py-1.5 font-medium">Created</th>
                <th className="py-1.5 font-medium" />
              </tr>
            </thead>
            <tbody>
              {keysState.keys.map((k) => (
                <tr key={k.id} className="border-b border-border last:border-0">
                  <td className="py-1.5 text-xs text-foreground">{k.label}</td>
                  <td className="py-1.5 text-xs text-muted-foreground">{k.role}</td>
                  <td className="py-1.5 text-xs text-muted-foreground">
                    {k.createdAt ? new Date(k.createdAt).toLocaleString() : "—"}
                  </td>
                  <td className="py-1.5 text-right">
                    <TypedConfirmAction
                      resourceName={k.label}
                      actionLabel="Revoke"
                      onConfirm={() => handleRevokeKey(k.id)}
                      pending={revokingKeyId === k.id}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>

      <section className="flex flex-col gap-3">
        <div>
          <h2 className="text-sm font-semibold text-foreground">IP allowlisting</h2>
          <p className="text-xs text-muted-foreground">
            Restricts which client addresses can reach this database&apos;s administrative API (what this dashboard
            itself uses). An empty list means unrestricted — allowlisting is opt-in.
          </p>
        </div>

        {allowlistState.error ? (
          <ErrorBanner code={allowlistState.error.code} message={allowlistState.error.message} onRetry={loadAllowlist} />
        ) : null}

        {lockoutWarning ? (
          <div role="alert" className="flex flex-col gap-2 rounded-md border border-destructive/30 bg-destructive/10 p-3 text-xs text-destructive">
            <p>{lockoutWarning}</p>
            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => handleSaveAllowlist(true)}
                disabled={savingAllowlist}
                className="w-fit rounded bg-destructive px-2 py-1 font-medium text-destructive-foreground disabled:opacity-40"
              >
                Save anyway
              </button>
              <button
                type="button"
                onClick={() => setLockoutWarning(null)}
                className="w-fit rounded px-2 py-1 text-muted-foreground hover:bg-muted"
              >
                Cancel
              </button>
            </div>
          </div>
        ) : null}

        <form onSubmit={handleAddDraftEntry} className="flex flex-wrap items-center gap-2 rounded-md border border-border p-3">
          <input
            aria-label="CIDR"
            placeholder="e.g. 10.0.0.0/8"
            value={newEntry.cidr}
            onChange={(e) => setNewEntry((f) => ({ ...f, cidr: e.target.value }))}
            className="w-48 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none focus:border-primary"
          />
          <input
            aria-label="Allowlist entry label"
            placeholder="Label (e.g. office)"
            value={newEntry.label}
            onChange={(e) => setNewEntry((f) => ({ ...f, label: e.target.value }))}
            className="w-40 rounded-md border border-border bg-background px-2 py-1.5 text-sm text-foreground outline-none focus:border-primary"
          />
          <button
            type="submit"
            className="rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted"
          >
            Add to list
          </button>
        </form>

        {allowlistState.phase === "loading" ? (
          <div className="h-16 animate-pulse rounded-md bg-muted" role="status" aria-label="Loading allowlist" />
        ) : (
          <>
            {draft.length === 0 ? (
              <p className="text-xs text-muted-foreground">No entries — every address is currently allowed.</p>
            ) : (
              <ul className="flex flex-col gap-1.5">
                {draft.map((entry, i) => (
                  <li
                    key={`${entry.cidr}-${i}`}
                    className="flex items-center justify-between gap-2 rounded border border-border px-2 py-1.5 text-xs"
                  >
                    <span>
                      <span className="font-mono text-foreground">{entry.cidr}</span>
                      {entry.label ? <span className="ml-2 text-muted-foreground">{entry.label}</span> : null}
                    </span>
                    <button
                      type="button"
                      onClick={() => handleRemoveDraftEntry(i)}
                      className="text-muted-foreground hover:text-destructive"
                    >
                      remove
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <button
              type="button"
              onClick={() => handleSaveAllowlist(false)}
              disabled={savingAllowlist}
              className="w-fit rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              {savingAllowlist ? "Saving…" : "Save allowlist"}
            </button>
          </>
        )}
      </section>
    </div>
  );
}
