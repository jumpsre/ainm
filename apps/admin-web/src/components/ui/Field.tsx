import { useId, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { cn } from "./cn";

const base =
  "min-h-11 rounded-sm border border-(--color-border) bg-(--color-surface) px-3 text-sm text-(--color-fg) " +
  "placeholder:text-(--color-fg-muted) aria-invalid:border-(--color-danger)";
const control = `${base} w-full`;

type Shared = { label: string; hint?: string; error?: string };

/** How wide a text field is: the whole column, or a number's width (docs/design/10-ui-ux.md 4.2.3). */
type Width = "full" | "number";

function Wrapper({ id, label, hint, error, children }: Shared & { id: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-2">
      <label htmlFor={id} className="text-sm font-medium">
        {label}
      </label>
      {children}
      {hint && !error ? (
        <p id={`${id}-hint`} className="m-0 text-xs text-(--color-fg-muted)">
          {hint}
        </p>
      ) : null}
      {error ? (
        <p id={`${id}-error`} role="alert" className="m-0 text-xs text-(--color-danger)">
          {error}
        </p>
      ) : null}
    </div>
  );
}

/**
 * A one-line field. `suffix` is the unit, shown after the box rather than in
 * the label; `width="number"` makes the box as wide as a number needs.
 */
export function TextField({
  label,
  hint,
  error,
  className,
  suffix,
  width = "full",
  ...rest
}: Shared & InputHTMLAttributes<HTMLInputElement> & { suffix?: string; width?: Width }) {
  const id = useId();
  const input = (
    <input
      id={id}
      aria-invalid={error ? true : undefined}
      aria-describedby={[error ? `${id}-error` : hint ? `${id}-hint` : "", suffix ? `${id}-unit` : ""].filter(Boolean).join(" ") || undefined}
      className={cn(width === "number" ? `${base} w-40` : control, className)}
      {...rest}
    />
  );
  return (
    <Wrapper id={id} label={label} hint={hint} error={error}>
      {suffix ? (
        <span className="flex items-center gap-2">
          {input}
          <span id={`${id}-unit`} className="text-sm text-(--color-fg-muted)">
            {suffix}
          </span>
        </span>
      ) : (
        input
      )}
    </Wrapper>
  );
}

/** Several lines of text, such as a list to import. */
export function TextAreaField({ label, hint, error, className, ...rest }: Shared & TextareaHTMLAttributes<HTMLTextAreaElement>) {
  const id = useId();
  return (
    <Wrapper id={id} label={label} hint={hint} error={error}>
      <textarea
        id={id}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-error` : hint ? `${id}-hint` : undefined}
        className={cn(control, "py-2 font-mono", className)}
        {...rest}
      />
    </Wrapper>
  );
}

/** One choice out of a few, each on its own line. */
export function RadioGroup<Value extends string>({
  legend,
  value,
  options,
  onChange,
}: {
  legend: string;
  value: Value | "";
  options: Array<{ value: Value; label: ReactNode }>;
  onChange: (value: Value) => void;
}) {
  const name = useId();
  return (
    <fieldset className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
      <legend className="p-0 pb-2 text-sm font-medium">{legend}</legend>
      {options.map((option) => (
        <label key={option.value} className="flex min-h-11 cursor-pointer items-center gap-3 rounded-sm border border-(--color-border) bg-(--color-surface) px-3 py-2 text-sm">
          <input type="radio" name={name} className="accent-(--color-primary)" checked={value === option.value} onChange={() => onChange(option.value)} />
          <span className="min-w-0 flex-1">{option.label}</span>
        </label>
      ))}
    </fieldset>
  );
}

export function SelectField({
  label,
  hint,
  error,
  className,
  children,
  ...rest
}: Shared & SelectHTMLAttributes<HTMLSelectElement>) {
  const id = useId();
  return (
    <Wrapper id={id} label={label} hint={hint} error={error}>
      <select
        id={id}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-error` : hint ? `${id}-hint` : undefined}
        className={cn(control, className)}
        {...rest}
      >
        {children}
      </select>
    </Wrapper>
  );
}

export function Switch({
  label,
  checked,
  onChange,
  disabled,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <label className="inline-flex min-h-11 cursor-pointer items-center gap-3 text-sm">
      <input
        type="checkbox"
        role="switch"
        className="h-5 w-9 cursor-pointer accent-(--color-primary)"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  );
}
