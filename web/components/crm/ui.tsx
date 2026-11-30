import Link from "next/link";
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

export function PageHeader({
  title,
  description,
  actions,
  eyebrow,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
  eyebrow?: string;
}) {
  return (
    <div className="flex flex-col gap-4 border-b border-crm-line pb-5 sm:flex-row sm:items-end sm:justify-between">
      <div className="min-w-0">
        {eyebrow ? (
          <p className="mb-1 text-[11px] font-semibold uppercase tracking-[0.14em] text-crm-muted">
            {eyebrow}
          </p>
        ) : null}
        <h1 className="truncate text-[26px] font-semibold leading-tight tracking-[-0.02em] text-crm-text">
          {title}
        </h1>
        {description ? (
          <p className="mt-1.5 max-w-2xl text-[13px] leading-relaxed text-crm-muted">{description}</p>
        ) : null}
      </div>
      {actions ? <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  );
}

export function KpiCard({
  label,
  value,
  hint,
  delta,
  deltaTone = "neutral",
  icon: Icon,
}: {
  label: string;
  value: string;
  hint?: string;
  delta?: string;
  deltaTone?: "up" | "down" | "neutral";
  icon?: LucideIcon;
}) {
  const deltaClass =
    deltaTone === "up"
      ? "text-emerald-700 bg-emerald-50"
      : deltaTone === "down"
        ? "text-rose-700 bg-rose-50"
        : "text-crm-muted bg-crm-hover";
  return (
    <div className="crm-card p-4">
      <div className="flex items-start justify-between gap-3">
        <p className="text-[12px] font-medium text-crm-muted">{label}</p>
        {Icon ? <Icon className="h-4 w-4 text-crm-muted" strokeWidth={1.8} /> : null}
      </div>
      <p className="tabular mt-3 text-[24px] font-semibold leading-none tracking-tight text-crm-text">
        {value}
      </p>
      <div className="mt-3 flex items-center gap-2">
        {delta ? (
          <span className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${deltaClass}`}>
            {delta}
          </span>
        ) : null}
        {hint ? <span className="truncate text-[11px] text-crm-muted">{hint}</span> : null}
      </div>
    </div>
  );
}

export function SectionCard({
  title,
  description,
  action,
  children,
  className = "",
  bodyClassName = "p-4",
}: {
  title?: string;
  description?: string;
  action?: ReactNode;
  children: ReactNode;
  className?: string;
  bodyClassName?: string;
}) {
  return (
    <section className={`crm-card overflow-hidden ${className}`}>
      {title || action ? (
        <div className="flex items-start justify-between gap-3 border-b border-crm-line px-4 py-3">
          <div className="min-w-0">
            <h2 className="text-[13px] font-semibold text-crm-text">{title}</h2>
            {description ? <p className="mt-0.5 text-[11px] text-crm-muted">{description}</p> : null}
          </div>
          {action ? <div className="shrink-0">{action}</div> : null}
        </div>
      ) : null}
      <div className={bodyClassName}>{children}</div>
    </section>
  );
}

export function StatusPill({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: "neutral" | "good" | "warn" | "danger" | "accent";
}) {
  const tones: Record<string, string> = {
    neutral: "border-crm-line bg-crm-hover text-crm-muted",
    good: "border-emerald-200 bg-emerald-50 text-emerald-700",
    warn: "border-amber-200 bg-amber-50 text-amber-800",
    danger: "border-rose-200 bg-rose-50 text-rose-700",
    accent: "border-vermillion/20 bg-vermillion/5 text-vermillion-dark",
  };
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium ${tones[tone]}`}
    >
      {children}
    </span>
  );
}

export function EmptyState({
  icon: Icon,
  title,
  description,
  action,
}: {
  icon?: LucideIcon;
  title: string;
  description?: string;
  action?: { href: string; label: string };
}) {
  return (
    <div className="flex flex-col items-center justify-center px-6 py-10 text-center">
      {Icon ? (
        <span className="mb-3 flex h-10 w-10 items-center justify-center rounded-full border border-crm-line bg-crm-hover">
          <Icon className="h-4 w-4 text-crm-muted" strokeWidth={1.8} />
        </span>
      ) : null}
      <p className="text-[13px] font-medium text-crm-text">{title}</p>
      {description ? <p className="mt-1 max-w-sm text-[12px] text-crm-muted">{description}</p> : null}
      {action ? (
        <Link
          href={action.href}
          className="mt-4 inline-flex h-8 items-center rounded-md bg-crm-text px-3 text-[12px] font-medium text-white transition hover:bg-black"
        >
          {action.label}
        </Link>
      ) : null}
    </div>
  );
}

export function MiniBars({
  values,
  labels,
  height = 132,
}: {
  values: number[];
  labels: string[];
  height?: number;
}) {
  const max = Math.max(1, ...values);
  return (
    <div className="flex items-end gap-1.5" style={{ height }}>
      {values.map((value, index) => (
        <div key={`${labels[index]}-${index}`} className="group flex h-full flex-1 flex-col justify-end">
          <div
            className="w-full rounded-t-[3px] bg-vermillion/80 transition group-hover:bg-vermillion"
            style={{ height: `${Math.max(3, Math.round((value / max) * 100))}%` }}
            title={`${labels[index]}: ₹${(value / 100).toLocaleString("en-IN")}`}
          />
        </div>
      ))}
    </div>
  );
}

export function ProgressBar({
  value,
  tone = "accent",
}: {
  value: number;
  tone?: "accent" | "good" | "warn" | "danger";
}) {
  const colors: Record<string, string> = {
    accent: "bg-vermillion",
    good: "bg-emerald-500",
    warn: "bg-amber-500",
    danger: "bg-rose-500",
  };
  return (
    <div className="h-1.5 w-full overflow-hidden rounded-full bg-crm-hover">
      <div
        className={`h-full rounded-full ${colors[tone]}`}
        style={{ width: `${Math.max(0, Math.min(100, value))}%` }}
      />
    </div>
  );
}
