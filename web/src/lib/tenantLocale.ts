import { useEffect, useState } from "react";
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
 * the locale changes. The returned number changes only when that refresh found
 * another locale than the cached one: used as the page's `key`, it remounts
 * content (including memoized cards) already painted with the old one. Saving
 * in settings does not change it, so the settings form keeps its state.
 */
export function useTenantLocaleSync(): number {
  useLocale();
  const [epoch, setEpoch] = useState(0);
  useEffect(() => {
    const tenantId = getSessionIdentity()?.tenant_id;
    if (!tenantId || !getToken()) return;
    loadTenantLocale(tenantId)
      .then((changed) => {
        if (changed) setEpoch((value) => value + 1);
      })
      .catch(() => {
        // best effort: keep the cached locale
      });
  }, []);
  return epoch;
}
