"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  ArrowDownRight,
  ArrowUpRight,
  CircleAlert,
  IndianRupee,
  Mic,
  Package,
  Plus,
  Receipt,
  Sparkles,
  Users,
  Wallet,
} from "lucide-react";
import {
  api,
  destination,
  getMe,
  type ActivityEvent,
  type Analytics,
  type Me,
  type Meta,
} from "@/lib/api";
import { inr, qty as fmtQty } from "@/lib/format";
import { normalizeLang, translator } from "@/lib/i18n";
import { EmptyState, KpiCard, MiniBars, PageHeader, ProgressBar, SectionCard, StatusPill } from "@/components/crm/ui";

type Range = "7d" | "30d" | "90d" | "12m";

const RANGES: { id: Range; label: string }[] = [
  { id: "7d", label: "7 days" },
  { id: "30d", label: "30 days" },
  { id: "90d", label: "90 days" },
  { id: "12m", label: "12 months" },
];

function compactINR(paise: number): string {
  return new Intl.NumberFormat("en-IN", {
    style: "currency",
    currency: "INR",
    notation: "compact",
    maximumFractionDigits: 1,
  }).format(paise / 100);
}

export default function DashboardPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [analytics, setAnalytics] = useState<Analytics | null>(null);
  const [activity, setActivity] = useState<ActivityEvent[]>([]);
  const [range, setRange] = useState<Range>("30d");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    Promise.all([getMe(), api.meta()])
      .then(([m, info]) => {
        if (!m) {
          router.replace("/login");
          return;
        }
        if (m.onboarding.required) {
          router.replace(destination(m));
          return;
        }
        setMe(m);
        setMeta(info);
      })
      .catch(() => setError("Could not load the workspace. Refresh the page."));
  }, [router]);

  useEffect(() => {
    setLoading(true);
    Promise.all([api.analytics(range), api.activity("all", 7)])
      .then(([stats, feed]) => {
        setAnalytics(stats);
        setActivity(feed.events ?? []);
      })
      .catch(() => setError("Could not load analytics."))
      .finally(() => setLoading(false));
  }, [range]);

  const lang = normalizeLang(me?.business?.ui_language);
  const t = useMemo(() => translator(lang), [lang]);
  const rangeLabel = RANGES.find((entry) => entry.id === range)?.label ?? "30 days";
  const kpis = analytics?.kpis;
  const agingTotal = analytics?.aging.reduce((sum, bucket) => sum + bucket.value, 0) ?? 0;
  const hour = new Date().getHours();
  const greeting = hour < 12 ? t("Good morning", "सुप्रभात") : hour < 17 ? t("Good afternoon", "नमस्कार") : t("Good evening", "शुभ संध्या");
  const firstName = me?.user.name?.split(" ")[0] ?? "there";
  const overdue = analytics?.aging.slice(1).reduce((sum, bucket) => sum + bucket.value, 0) ?? 0;

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow={t("Dashboard", "डैशबोर्ड")}
        title={loading ? "Loading workspace…" : `${greeting}, ${firstName}`}
        description={t(
          `Here is what is happening at ${me?.business?.name ?? "your business"}.`,
          `${me?.business?.name ?? "आपके धंधे"} की आज की स्थिति।`,
        )}
        actions={
          <>
            <div className="flex items-center rounded-md border border-crm-line bg-white p-0.5">
              {RANGES.map((entry) => (
                <button
                  key={entry.id}
                  onClick={() => setRange(entry.id)}
                  className={`h-7 rounded px-2.5 text-[11px] font-medium transition ${
                    range === entry.id ? "bg-crm-active text-crm-text" : "text-crm-muted hover:text-crm-text"
                  }`}
                >
                  {entry.label}
                </button>
              ))}
            </div>
            <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">
              <Mic className="h-3.5 w-3.5 text-vermillion" />
              {t("Ask Vocalflow", "बोलकर पूछिए")}
            </Link>
            <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark">
              <Plus className="h-3.5 w-3.5" />
              {t("New bill", "नया बिल")}
            </Link>
          </>
        }
      />

      <div className="flex flex-wrap items-center gap-2 text-[11px] text-crm-muted">
        <StatusPill tone="good">
          <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
          {meta?.modes.stt.name === "deepgram" ? "Deepgram" : meta?.modes.stt.name === "sarvam" ? "Sarvam" : "Parakeet"} ready
        </StatusPill>
        <StatusPill>{meta?.modes.llm.available ? `Cleanup: ${meta.modes.llm.model ?? "Groq"}` : "Rules only"}</StatusPill>
        <span>·</span>
        <span>{kpis?.bills ?? 0} bills · {kpis?.customers ?? 0} customers · {kpis?.payments ?? 0} payments</span>
      </div>

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard
          label={`${t("Sales", "बिक्री")} · ${rangeLabel}`}
          value={compactINR(kpis?.sales_paise ?? 0)}
          hint={`${kpis?.bills ?? 0} bills`}
          delta={kpis ? (kpis.previous_sales_paise > 0 ? `${kpis.sales_delta_pct > 0 ? "+" : ""}${kpis.sales_delta_pct}%` : "No prior period") : undefined}
          deltaTone={kpis && kpis.previous_sales_paise > 0 ? (kpis.sales_delta_pct > 0 ? "up" : kpis.sales_delta_pct < 0 ? "down" : "neutral") : "neutral"}
          icon={IndianRupee}
        />
        <KpiCard
          label={t("Outstanding udhaar", "बाकी उधार")}
          value={compactINR(kpis?.outstanding_paise ?? 0)}
          hint={`${compactINR(kpis?.overdue_paise ?? 0)} overdue`}
          icon={Wallet}
        />
        <KpiCard
          label={t("Collected", "वसूली")}
          value={compactINR(kpis?.collected_paise ?? 0)}
          hint={`${kpis?.payments ?? 0} payments in range`}
          icon={Receipt}
        />
        <KpiCard
          label={t("Stock value", "स्टॉक मूल्य")}
          value={compactINR(kpis?.stock_value_paise ?? 0)}
          hint={`${kpis?.low_stock ?? 0} low · ${kpis?.out_of_stock ?? 0} out`}
          icon={Package}
        />
      </div>

      <div className="grid gap-3 xl:grid-cols-[1.5fr_1fr]">
        <SectionCard
          title={t("Revenue", "बिक्री")}
          description={`${rangeLabel} · compared with the previous period`}
          action={
            <span className="flex items-center gap-1 text-[11px] text-crm-muted">
              {(kpis?.previous_sales_paise ?? 0) === 0 ? (
                <span className="text-crm-muted">No prior period</span>
              ) : (
                <>
                  {(kpis?.sales_delta_pct ?? 0) >= 0 ? <ArrowUpRight className="h-3.5 w-3.5 text-emerald-600" /> : <ArrowDownRight className="h-3.5 w-3.5 text-rose-600" />}
                  {(kpis?.sales_delta_pct ?? 0) >= 0 ? "+" : ""}
                  {kpis?.sales_delta_pct ?? 0}%
                </>
              )}
            </span>
          }
        >
          <div className="flex items-baseline justify-between">
            <p className="tabular text-[22px] font-semibold text-crm-text">{inr(kpis?.sales_paise ?? 0)}</p>
            <p className="text-[11px] text-crm-muted">{rangeLabel}</p>
          </div>
          <div className="mt-4">
            <MiniBars values={(analytics?.sales_series ?? []).map((point) => point.value)} labels={(analytics?.sales_series ?? []).map((point) => point.label)} height={150} />
          </div>
          <div className="mt-2 flex justify-between text-[10px] text-crm-muted">
            <span>{analytics?.sales_series[0]?.label ?? ""}</span>
            <span>{analytics?.sales_series[analytics.sales_series.length - 1]?.label ?? ""}</span>
          </div>
        </SectionCard>

        <SectionCard title={t("Receivables", "बाकी")} description="Outstanding by age" action={<Link href="/analytics" className="text-[11px] font-medium text-vermillion hover:underline">Analytics →</Link>}>
          <div className="flex items-baseline justify-between">
            <p className="tabular text-[22px] font-semibold text-crm-text">{inr(agingTotal)}</p>
            <p className="text-[11px] text-crm-muted">open</p>
          </div>
          <div className="mt-4 space-y-3">
            {(analytics?.aging ?? []).map((bucket, index) => (
              <div key={bucket.label}>
                <div className="mb-1 flex items-center justify-between text-[11px]">
                  <span className="text-crm-muted">{bucket.label}</span>
                  <span className="tabular font-medium text-crm-text">{inr(bucket.value)}</span>
                </div>
                <ProgressBar value={agingTotal > 0 ? (bucket.value / agingTotal) * 100 : 0} tone={index === 0 ? "good" : index === 1 ? "warn" : "danger"} />
              </div>
            ))}
          </div>
          <div className="mt-4 flex items-center gap-1.5 rounded-md bg-amber-50 px-2.5 py-2 text-[11px] text-amber-900">
            <CircleAlert className="h-3.5 w-3.5 shrink-0" />
            {overdue > 0 ? `${inr(overdue)} is more than 30 days old.` : "No balances over 30 days."}
          </div>
        </SectionCard>
      </div>

      <div className="grid gap-3 lg:grid-cols-3">
        <SectionCard title={t("Top customers by balance", "सबसे ज़्यादा बाकी")} action={<Link href="/customers" className="text-[11px] font-medium text-vermillion hover:underline">All →</Link>} bodyClassName="p-0">
          {(analytics?.top_customers ?? []).filter((customer) => customer.due_paise > 0).length === 0 ? (
            <EmptyState icon={Users} title="No pending balances" description="Every customer is settled." />
          ) : (
            <ul className="divide-y divide-crm-line">
              {(analytics?.top_customers ?? []).filter((customer) => customer.due_paise > 0).slice(0, 5).map((customer) => (
                <li key={customer.name}>
                  <Link href={customer.id ? `/customers/${customer.id}` : "/customers"} className="crm-row flex items-center gap-3 px-4 py-3 transition">
                    <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-crm-hover text-[10px] font-semibold text-crm-text">
                      {customer.name.split(" ").slice(0, 2).map((part) => part[0]?.toUpperCase()).join("")}
                    </span>
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[12px] font-medium text-crm-text">{customer.name}</p>
                      <p className="truncate text-[10px] text-crm-muted">{customer.bills} bills</p>
                    </div>
                    <span className="tabular text-[12px] font-semibold text-crm-text">{inr(customer.due_paise)}</span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </SectionCard>

        <SectionCard title={t("Low stock", "कम स्टॉक")} action={<Link href="/stock" className="text-[11px] font-medium text-vermillion hover:underline">Inventory →</Link>} bodyClassName="p-0">
          {(analytics?.inventory.low_stock ?? []).length === 0 && (analytics?.inventory.out_of_stock ?? []).length === 0 ? (
            <EmptyState icon={Package} title="Stock looks healthy" description="Nothing is below its threshold." />
          ) : (
            <ul className="divide-y divide-crm-line">
              {[...(analytics?.inventory.out_of_stock ?? []), ...(analytics?.inventory.low_stock ?? [])].slice(0, 5).map((item) => (
                <li key={item.name} className="flex items-center gap-3 px-4 py-3">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-[12px] font-medium text-crm-text">{item.name}</p>
                    <p className="text-[10px] text-crm-muted">Reorder soon</p>
                  </div>
                  <p className="tabular text-[12px] font-semibold text-rose-600">{fmtQty(item.qty)} {item.unit}</p>
                </li>
              ))}
            </ul>
          )}
        </SectionCard>

        <SectionCard title={t("Recent activity", "हाल की गतिविधि")} action={<Link href="/activity" className="text-[11px] font-medium text-vermillion hover:underline">All →</Link>} bodyClassName="p-0">
          {activity.length === 0 ? (
            <EmptyState icon={Sparkles} title="No activity yet" description="Add a customer or make a bill to get started." />
          ) : (
            <ul className="divide-y divide-crm-line">
              {activity.map((event) => (
                <li key={event.id}>
                  <Link href={event.href} className="crm-row flex items-start gap-3 px-4 py-3 transition">
                    <span className={`mt-1 h-1.5 w-1.5 shrink-0 rounded-full ${event.tone === "good" ? "bg-emerald-500" : event.tone === "accent" ? "bg-vermillion" : event.tone === "warn" ? "bg-amber-500" : "bg-crm-line"}`} />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[12px] font-medium text-crm-text">{event.title}</p>
                      <p className="truncate text-[10px] text-crm-muted">{event.detail}</p>
                    </div>
                    <div className="text-right">
                      {event.amount_paise ? <p className="tabular text-[11px] font-medium text-crm-text">{inr(event.amount_paise)}</p> : null}
                      <p className="text-[10px] text-crm-muted">{new Date(event.date).toLocaleDateString("en-IN", { day: "numeric", month: "short" })}</p>
                    </div>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </SectionCard>
      </div>

      <SectionCard title={t("Quick actions", "झटपट काम")} description="Start anything with a tap or with your voice.">
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          {[
            { href: "/voice", label: "Add customer", hint: "Name and phone", icon: Users },
            { href: "/voice", label: "Make a bill", hint: "Add lines by voice", icon: Receipt },
            { href: "/voice", label: "Add stock", hint: "Purchase or opening", icon: Package },
            { href: "/voice", label: "Record payment", hint: "Udhaar or advance", icon: Wallet },
          ].map((action) => {
            const Icon = action.icon;
            return (
              <Link key={action.label} href={action.href} className="group flex items-center gap-3 rounded-md border border-crm-line bg-white px-3 py-3 transition hover:border-vermillion/30 hover:bg-vermillion/[0.02]">
                <span className="flex h-8 w-8 items-center justify-center rounded-md bg-crm-hover text-crm-muted transition group-hover:bg-vermillion/10 group-hover:text-vermillion">
                  <Icon className="h-4 w-4" strokeWidth={1.8} />
                </span>
                <div className="min-w-0">
                  <p className="text-[12px] font-medium text-crm-text">{action.label}</p>
                  <p className="truncate text-[10px] text-crm-muted">{action.hint}</p>
                </div>
              </Link>
            );
          })}
        </div>
      </SectionCard>
    </div>
  );
}
