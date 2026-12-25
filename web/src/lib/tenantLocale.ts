import { useEffect } from "react";
import { getSessionIdentity, getTenant, getToken } from "./api";
import { getLocaleWrites, setLocale, useLocale } from "./locale";

/**
 * Reads `config.locale` from the caller's own tenant and applies it. Returns
 * whether the locale changed. A locale saved in settings while the request was
 * in flight is newer than the response and wins.
 */
export async function loadTenantLocale(tenantId: string): Promise<boolean> {
  const writes = getLocaleWrites();
  const tenant = await getTenant(tenantId);
  return getLocaleWrites() === writes && setLocale(tenant.config?.locale);
}

/**
 * Refreshes the tenant locale once per shell load and re-renders the shell when
 * the locale changes. Pages re-render through `localizedPage`; nothing is
 * remounted, so text typed before the response arrives is kept.
 */
export function useTenantLocaleSync(): void {
  useLocale();
  useEffect(() => {
    const tenantId = getSessionIdentity()?.tenant_id;
    if (!tenantId || !getToken()) return;
    loadTenantLocale(tenantId).catch(() => {
      // best effort: keep the cached locale
    });
  }, []);
}
