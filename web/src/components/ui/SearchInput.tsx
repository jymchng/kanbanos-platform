import type { InputHTMLAttributes } from "react";
import { Input } from "./Input";
import { cn } from "./cn";

export interface SearchInputProps extends Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> {
  value: string;
  onChange: (value: string) => void;
  /** Called after the value is cleared (for example to reset a filter). */
  onClear?: () => void;
}

/**
 * Text input with a one-click clear affordance. The clear button only exists
 * while there is text, and it is a real button (not a browser-only search
 * decoration) so it is reachable by keyboard and announced.
 */
export function SearchInput({ value, onChange, onClear, className, ...rest }: SearchInputProps) {
  return (
    <div className="relative min-w-0">
      <Input
        {...rest}
        type="search"
        value={value}
        onChange={(event) => onChange(event.target.value)}
        onKeyDown={(event) => {
          rest.onKeyDown?.(event);
          if (event.key !== "Escape" || event.defaultPrevented || !value) return;
          event.preventDefault();
          onChange("");
          onClear?.();
        }}
        className={cn("pe-7 [&::-webkit-search-cancel-button]:hidden", className)}
      />
      {value ? (
        <button
          type="button"
          aria-label="Clear search"
          onClick={() => {
            onChange("");
            onClear?.();
          }}
          className="absolute inset-y-0 end-1 my-auto h-5 w-5 rounded text-xs text-slate-500 hover:bg-slate-800 hover:text-slate-200"
        >
          ×
        </button>
      ) : null}
    </div>
  );
}
