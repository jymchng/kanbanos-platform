import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import { ApiError, getConfigEffective, listConfigs, listWorkspaces, login, setSessionIdentity, setToken } from "@/lib/api";
import { setLocale } from "@/lib/locale";
import { loadTenantLocale } from "@/lib/tenantLocale";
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

async function tryLoadLocale(tenantId: string): Promise<void> {
  // Never keep the locale of a previously signed-in tenant.
  setLocale(null);
  try {
    await loadTenantLocale(tenantId);
  } catch {
    // formatting falls back to the browser locale
  }
}

function DrawerStack() {
  const drawers = [
    { label: "A – F", open: false },
    { label: "G – M", open: true },
    { label: "N – Z", open: false },
  ];
  return (
    <div aria-hidden className="relative mt-10 max-w-sm space-y-2.5">
      {drawers.map((drawer) => (
        <div
          key={drawer.label}
          className="relative border border-slate-700 bg-slate-900 px-3 py-3 shadow-sm"
        >
          <div className="flex items-center justify-between gap-4">
            <span className="label-holder">{drawer.label}</span>
            <span className="h-2.5 w-12 rounded-full border border-slate-700 bg-slate-950 shadow-inner" />
          </div>
          {drawer.open ? (
            <div className="relative mt-3 border border-slate-800 bg-slate-950 px-3 py-2">
              <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">
                Record · 042 · in circulation
              </p>
              <p className="mt-1 text-xs leading-5 text-slate-400">
                Boards, cards, entities, agents. Everything the org works on, filed in one place.
              </p>
            </div>
          ) : null}
        </div>
      ))}
    </div>
  );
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
      await Promise.all([tryLoadTerminology(), tryLoadLocale(result.identity.tenant_id)]);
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
    <div className="flex min-h-screen bg-slate-950">
      <aside className="hidden w-[44%] max-w-xl flex-col justify-between border-r border-slate-800 px-10 py-8 md:flex">
        <div>
          <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">Work catalogue · reading room</p>
          <h1 className="mt-3 text-3xl font-bold tracking-tight text-slate-100">KanbanOS</h1>
          <p className="mt-2 max-w-xs text-sm leading-6 text-slate-400">
            Configuration-driven work orchestration. The hierarchy, the workflows and the words are yours to set.
          </p>
          <DrawerStack />
        </div>
        <p className="font-mono text-[10px] uppercase tracking-label text-slate-600">
          Multi-tenant · self-hosted · MIT
        </p>
      </aside>

      <main className="flex flex-1 items-center justify-center px-4 py-10">
        <div className="w-full max-w-sm">
          <div className="mb-6 md:hidden">
            <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">Work catalogue</p>
            <p className="mt-1 text-xl font-bold tracking-tight text-slate-100">KanbanOS</p>
            <p className="mt-1 text-xs text-slate-500">Configuration-driven work orchestration</p>
          </div>

          <Card>
            <CardHeader className="flex items-center justify-between">
              <CardTitle>Sign in</CardTitle>
              <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">Accession</span>
            </CardHeader>
            <CardContent>
              <form onSubmit={handleSubmit} className="space-y-4">
                <div className="space-y-1.5">
                  <label htmlFor="tenant" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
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
                  <label htmlFor="username" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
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
                  <label htmlFor="password" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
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
                  <div
                    role="alert"
                    className="flex items-start gap-2 rounded border border-red-700 bg-red-950 px-3 py-2 text-xs leading-5 text-red-300"
                  >
                    <span aria-hidden className="mt-1 h-1.5 w-1.5 shrink-0 rounded-full bg-red-600" />
                    <span>{error}</span>
                  </div>
                ) : null}
                <Button type="submit" className="w-full" disabled={submitting}>
                  {submitting ? (
                    <>
                      <Spinner className="h-4 w-4" label="" />
                      Signing in
                    </>
                  ) : (
                    "Sign in"
                  )}
                </Button>
              </form>
            </CardContent>
          </Card>

          <p className="mt-4 text-center font-mono text-[10px] uppercase tracking-label text-slate-600">
            KanbanOS · work catalogue
          </p>
        </div>
      </main>
    </div>
  );
}
