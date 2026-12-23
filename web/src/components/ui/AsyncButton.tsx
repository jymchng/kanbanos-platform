import { Button } from "./Button";
import type { ButtonProps } from "./Button";
import { Spinner } from "./Spinner";

export interface AsyncButtonProps extends ButtonProps {
  /** Shows a spinner, sets aria-busy and blocks further clicks. */
  loading?: boolean;
  /** Text shown while loading (defaults to the normal children). */
  loadingLabel?: string;
}

/**
 * Button for actions with an in-flight state. The busy state is announced with
 * aria-busy and the button is disabled, so a double click cannot start the same
 * write twice.
 */
export function AsyncButton({
  loading = false,
  loadingLabel,
  children,
  disabled,
  ...rest
}: AsyncButtonProps) {
  return (
    <Button {...rest} disabled={disabled || loading} aria-busy={loading || undefined}>
      {loading ? <Spinner className="h-3 w-3 text-current" /> : null}
      {loading ? (loadingLabel ?? children) : children}
    </Button>
  );
}
