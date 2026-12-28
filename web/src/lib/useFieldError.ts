import { useCallback, useEffect, useId, useState } from "react";
import { errField } from "./errors";

/**
 * Points at the input that the server's error names. Render the message in an
 * element with `errorId`, and spread `at("<request field>")` on each input. The
 * input is focused once the error is shown.
 */
export function useFieldError() {
  const errorId = useId();
  const [invalid, setInvalid] = useState<{ field: string | null }>({ field: null });

  useEffect(() => {
    if (invalid.field === null) return;
    document.querySelector<HTMLElement>(`[aria-invalid="true"][aria-describedby="${errorId}"]`)?.focus();
  }, [invalid, errorId]);

  return {
    errorId,
    /** Takes any error, or null to point at nothing. */
    point: useCallback((e: unknown) => setInvalid({ field: errField(e) }), []),
    at: (field: string) =>
      invalid.field === field ? ({ "aria-invalid": true, "aria-describedby": errorId } as const) : {},
  };
}
