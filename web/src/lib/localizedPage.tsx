import { lazy, type ComponentType } from "react";
import { useLocale } from "./locale";

/**
 * A lazy route page that re-renders in place when the locale changes. The
 * router keeps route elements stable, so a re-render of the shell alone does
 * not reach the page. Not remounting keeps drafts, open dialogs and scroll.
 *
 * `memo` components do not re-render with their page: those that format values
 * call `useLocale()` themselves (checked by formatGuard.test.ts).
 */
export function localizedPage(load: () => Promise<{ default: ComponentType }>): ComponentType {
  const Page = lazy(load);
  return function LocalizedPage() {
    useLocale();
    return <Page />;
  };
}
