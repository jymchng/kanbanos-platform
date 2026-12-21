import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import { ApiError, getConfigEffective, listConfigs, listWorkspaces, login, setSessionIdentity, setToken } from "@/lib/api";
import { storeTerminology, Terminology } from "@/lib/terminology";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/Card";
import { Input } from "@/components/ui/Input";
import { Spinner } from "@/components/ui/Spinner";

async function tryLoadTerminology(): Promise<void> {
  try {
    const configs = await listConfigs("naming");
    const first = configs[0];
    if (!first) return;
    const effective = await getConfigEffective(first.id);
    const doc = effective.document;
    if (!doc || typeof doc !== "object" || Array.isArray(doc)) return;
    const record = doc as Record<string, unknown>;
    const overrides: Partial<Terminology> = {};
    for (const key of ["task", "board", "project", "assignee", "status"] as const) {
      const value = record[key];
      if (typeof value === "string" && value.trim()) overrides[key] = value.trim();
    }
    storeTerminology(overrides);
  } catch {
    // terminology overrides are optional; ignore any failure here
  }
}

export default function LoginPage() {
  const navigate = useNavigate();
  const [tenantSlug, setTenantSlug] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!tenantSlug.trim() || !username.trim() || !password) {
      setError("Tenant, username, and password are required");
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const result = await login(tenantSlug.trim(), username.trim(), password);
      setToken(result.token);
      setSessionIdentity(result.identity);
      await tryLoadTerminology();
      const workspaces = await listWorkspaces();
      if (workspaces.length > 0) {
        navigate(`/workspaces/${workspaces[0].id}`, { replace: true });
      } else {
        navigate("/", { replace: true });
      }
    } catch (err) {
      if (err instanceof ApiError) {
        setError(`${err.message} (${err.code})`);
      } else {
        setError("Sign-in failed. Check your connection and try again.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="flex min-h-screen items-center justify-center bg-slate-950 px-4">
      <div className="w-full max-w-sm">
        <div className="mb-6 text-center">
          <p className="text-xl font-semibold tracking-tight text-indigo-400">KanbanOS</p>
          <p className="mt-1 text-xs text-slate-500">Configuration-driven work orchestration</p>
        </div>
        <Card>
          <CardHeader>
            <CardTitle>Sign in</CardTitle>
          </CardHeader>
          <CardContent>
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="space-y-1.5">
                <label htmlFor="tenant" className="block text-xs font-medium text-slate-400">
                  Tenant slug
                </label>
                <Input
                  id="tenant"
                  value={tenantSlug}
                  onChange={(e) => setTenantSlug(e.target.value)}
                  placeholder="tenant slug"
                  autoComplete="organization"
                  autoFocus
                />
              </div>
              <div className="space-y-1.5">
                <label htmlFor="username" className="block text-xs font-medium text-slate-400">
                  Username
                </label>
                <Input
                  id="username"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder="username"
                  autoComplete="username"
                />
              </div>
              <div className="space-y-1.5">
                <label htmlFor="password" className="block text-xs font-medium text-slate-400">
                  Password
                </label>
                <Input
                  id="password"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="password"
                  autoComplete="current-password"
                />
              </div>
              {error ? (
                <div className="rounded-md border border-red-900/60 bg-red-950/40 px-3 py-2 text-xs text-red-300">
                  {error}
                </div>
              ) : null}
              <Button type="submit" className="w-full" disabled={submitting}>
                {submitting ? (
                  <>
                    <Spinner className="h-4 w-4" />
                    Signing in
                  </>
                ) : (
                  "Sign in"
                )}
              </Button>
            </form>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
