import Link from "next/link";

export function Wordmark({ className = "" }: { className?: string }) {
  return (
    <Link href="/" className={`inline-flex items-baseline gap-2 ${className}`}>
      <span className="text-xl font-semibold tracking-tight">Vocalflow</span>
      <span className="h-2 w-2 translate-y-[-2px] rounded-full bg-vermillion" aria-hidden />
    </Link>
  );
}

export function Badge({
  children,
  tone = "neutral",
}: {
  children: React.ReactNode;
  tone?: "neutral" | "good" | "warn" | "accent";
}) {
  const tones: Record<string, string> = {
    neutral: "border-line bg-white text-ink",
    good: "border-teal/20 bg-teal-soft text-teal",
    warn: "border-amber-300 bg-amber-50 text-amber-900",
    accent: "border-vermillion/25 bg-vermillion/10 text-vermillion-dark",
  };
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium ${tones[tone]}`}
    >
      {children}
    </span>
  );
}

export function Field({
  label,
  hint,
  ...props
}: React.InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: string }) {
  const id = props.id ?? props.name;
  return (
    <label className="block" htmlFor={id}>
      <span className="mb-2 flex items-baseline justify-between gap-3">
        <span className="text-base font-medium">{label}</span>
        {hint ? <span className="text-xs text-muted">{hint}</span> : null}
      </span>
      <input
        {...props}
        id={id}
        className="h-14 w-full rounded-2xl border border-line bg-white px-4 text-lg outline-none transition focus:border-ink"
      />
    </label>
  );
}

export function ErrorNote({ children }: { children: React.ReactNode }) {
  return (
    <p
      role="alert"
      className="rounded-2xl border border-vermillion/30 bg-vermillion/5 px-4 py-3 text-sm text-vermillion-dark"
    >
      {children}
    </p>
  );
}
