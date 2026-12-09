import { cloneElement, type ReactElement, type ReactNode, useId } from "react";

import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

export const selectStyle = "min-h-9 w-full rounded-md border bg-background px-2 py-1 text-sm";

export function Field({ label, children }: { label: string; children: ReactElement<{ id?: string }> }) {
  const id = useId();
  return (
    <div className="grid gap-1 text-sm font-medium">
      <label htmlFor={id}>{label}</label>
      {cloneElement(children, { id })}
    </div>
  );
}

export function TextField({
  label,
  value,
  change,
  max = 160,
  required = false,
  multiline = false,
  secret = false,
}: {
  label: string;
  value: string;
  change: (value: string) => void;
  max?: number;
  required?: boolean;
  multiline?: boolean;
  secret?: boolean;
}) {
  const props = {
    value,
    onChange: (event: { target: { value: string } }) => change(event.target.value),
    maxLength: max,
    required,
  };
  return (
    <Field label={label}>
      {multiline ? (
        <Textarea {...props} rows={3} />
      ) : (
        <Input {...props} type={secret ? "password" : "text"} autoComplete={secret ? "off" : undefined} />
      )}
    </Field>
  );
}

export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="grid min-w-0 content-start gap-4 rounded-xl border bg-card p-4 sm:p-5">
      <h2 className="text-lg font-semibold">{title}</h2>
      {children}
    </section>
  );
}
