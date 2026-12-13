"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Database } from "lucide-react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

/**
 * /login: the dashboard's only unauthenticated page (outside the
 * "(dashboard)" route group, so it renders without AppShell's sidebar
 * — there is nothing to navigate to until a session exists). Submits
 * directly to this app's own /api/login route, never to the backend
 * from the browser (same rule as every other backend call,
 * lib/api.js).
 */
export default function LoginPage() {
  const router = useRouter();
  const [form, setForm] = useState({ database: "", username: "", password: "" });
  const [state, setState] = useState({ phase: "idle", error: null });

  async function handleSubmit(e) {
    e.preventDefault();
    setState({ phase: "submitting", error: null });
    try {
      const res = await fetch("/api/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(form),
      });
      const body = await res.json();
      if (!res.ok) {
        throw new Error(body?.error?.message || `login failed with status ${res.status}`);
      }
      router.push("/");
      router.refresh();
    } catch (err) {
      setState({ phase: "error", error: err.message });
    }
  }

  function update(field) {
    return (e) => setForm((f) => ({ ...f, [field]: e.target.value }));
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-6">
      <Card className="w-full max-w-sm">
        <CardHeader className="items-center text-center">
          <div className="flex items-center gap-2">
            <Database className="h-5 w-5 text-primary" aria-hidden="true" />
            <CardTitle className="font-mono text-base">Veyra Console</CardTitle>
          </div>
          <CardDescription>Sign in with a database administrator credential.</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="flex flex-col gap-3" onSubmit={handleSubmit}>
            <Field label="Database" name="database" value={form.database} onChange={update("database")} autoFocus />
            <Field label="Username" name="username" value={form.username} onChange={update("username")} />
            <Field
              label="Password"
              name="password"
              type="password"
              value={form.password}
              onChange={update("password")}
            />
            {state.phase === "error" && (
              <p role="alert" className="text-xs text-destructive">
                {state.error}
              </p>
            )}
            <button
              type="submit"
              disabled={state.phase === "submitting"}
              className="mt-2 rounded-md bg-primary px-3 py-2 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              {state.phase === "submitting" ? "Signing in…" : "Sign in"}
            </button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}

function Field({ label, name, value, onChange, type = "text", autoFocus = false }) {
  return (
    <label className="flex flex-col gap-1 text-xs text-muted-foreground">
      {label}
      <input
        name={name}
        type={type}
        value={value}
        onChange={onChange}
        autoFocus={autoFocus}
        required
        className="rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground outline-none focus:border-primary"
      />
    </label>
  );
}
