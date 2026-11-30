"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { IndianRupee, Package, TrendingUp, Users, Wallet } from "lucide-react";
import { api, destination, getMe, type Analytics, type Me } from "@/lib/api";
import { inr, qty as fmtQty } from "@/lib/format";
import { KpiCard, MiniBars, PageHeader, ProgressBar, SectionCard } from "@/components/crm/ui";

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

export default function AnalyticsPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [stats, setStats] = useState<Analytics | null>(null);
  const [range, setRange] = useState<Range>("30d");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    getMe().then((m) => {
      if (!m) {
        router.replace("/login");
        return;
      }
      if (m.onboarding.required) {
        router.replace(destination(m));
        return;
      }
      setMe(m);
    });
  }, [router]);

  useEffect(() => {
    setLoading(true);
    api
      .analytics(range)
      .then(setStats)
      .catch(() => setError("Could not load analytics."))
      .finally(() => setLoading(false));
  }, [range]);

  const rangeLabel = RANGES.find((entry) => entry.id === range)?.label ?? "30 days";
  const kpis = stats?.kpis;
  const agingTotal = stats?.aging.reduce((sum, bucket) => sum + bucket.value, 0) ?? 0;
  const gstTotal = (stats?.gst.cgst_paise ?? 0) + (stats?.gst.sgst_paise ?? 0) + (stats?.gst.igst_paise ?? 0);
  const averageBill = kpis?.average_bill_paise ?? 0;

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow="Analytics"
        title="Business analytics"
        description="Sales, collections, receivables, GST and inventory in one place."
        actions={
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
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard label={`Sales · ${rangeLabel}`} value={compactINR(kpis?.sales_paise ?? 0)} hint={`${kpis?.bills ?? 0} bills`} delta={kpis ? (kpis.previous_sales_paise > 0 ? `${kpis.sales_delta_pct > 0 ? "+" : ""}${kpis.sales_delta_pct}%` : "No prior period") : undefined} deltaTone={kpis && kpis.previous_sales_paise > 0 ? (kpis.sales_delta_pct > 0 ? "up" : kpis.sales_delta_pct < 0 ? "down" : "neutral") : "neutral"} icon={IndianRupee} />
        <KpiCard label="Collected" value={compactINR(kpis?.collected_paise ?? 0)} hint={`${kpis?.payments ?? 0} payments`} icon={Wallet} />
        <KpiCard label="Outstanding" value={compactINR(kpis?.outstanding_paise ?? 0)} hint={`${compactINR(kpis?.overdue_paise ?? 0)} over 30 days`} icon={Users} />
        <KpiCard label="Stock value" value={compactINR(kpis?.stock_value_paise ?? 0)} hint={`${kpis?.low_stock ?? 0} low · ${kpis?.out_of_stock ?? 0} out`} icon={Package} />
      </div>

      <div className="grid gap-3 xl:grid-cols-[1.5fr_1fr]">
        <SectionCard title="Sales trend" description={`${rangeLabel} · total ${inr(kpis?.sales_paise ?? 0)}`}>
          <MiniBars values={(stats?.sales_series ?? []).map((point) => point.value)} labels={(stats?.sales_series ?? []).map((point) => point.label)} height={190} />
          <div className="mt-2 flex justify-between text-[10px] text-crm-muted">
            <span>{stats?.sales_series[0]?.label}</span>
            <span>{stats?.sales_series[stats.sales_series.length - 1]?.label}</span>
          </div>
        </SectionCard>
        <SectionCard title="Receivable aging" description="Open balance by invoice age">
          <p className="tabular text-[22px] font-semibold text-crm-text">{inr(agingTotal)}</p>
          <div className="mt-4 space-y-3">
            {(stats?.aging ?? []).map((bucket, index) => (
              <div key={bucket.label}>
                <div className="mb-1 flex items-center justify-between text-[11px]">
                  <span className="text-crm-muted">{bucket.label}</span>
                  <span className="tabular font-medium text-crm-text">{inr(bucket.value)}</span>
                </div>
                <ProgressBar value={agingTotal > 0 ? (bucket.value / agingTotal) * 100 : 0} tone={index === 0 ? "good" : index === 1 ? "warn" : "danger"} />
              </div>
            ))}
          </div>
        </SectionCard>
      </div>

      <div className="grid gap-3 lg:grid-cols-3">
        <SectionCard title="Top customers" description="By sales in range" bodyClassName="p-0">
          {(stats?.top_customers ?? []).length === 0 ? (
            <p className="px-4 py-8 text-center text-[12px] text-crm-muted">No sales in this range.</p>
          ) : (
            <ul className="divide-y divide-crm-line">
              {(stats?.top_customers ?? []).map((customer) => (
                <li key={customer.name} className="flex items-center justify-between gap-3 px-4 py-2.5">
                  <div className="min-w-0">
                    <p className="truncate text-[12px] font-medium text-crm-text">{customer.name}</p>
                    <p className="text-[10px] text-crm-muted">{customer.bills} bill{customer.bills === 1 ? "" : "s"}</p>
                  </div>
                  <span className="tabular text-[12px] font-semibold text-crm-text">{inr(customer.sales_paise)}</span>
                </li>
              ))}
            </ul>
          )}
        </SectionCard>

        <SectionCard title="Top items" description="By revenue in range" bodyClassName="p-0">
          {(stats?.top_items ?? []).length === 0 ? (
            <p className="px-4 py-8 text-center text-[12px] text-crm-muted">No item sales in this range.</p>
          ) : (
            <ul className="divide-y divide-crm-line">
              {(stats?.top_items ?? []).map((item) => (
                <li key={item.name} className="flex items-center justify-between gap-3 px-4 py-2.5">
                  <div className="min-w-0">
                    <p className="truncate text-[12px] font-medium text-crm-text">{item.name}</p>
                    <p className="text-[10px] text-crm-muted">{fmtQty(item.qty)} {item.unit}</p>
                  </div>
                  <span className="tabular text-[12px] font-semibold text-crm-text">{inr(item.revenue_paise)}</span>
                </li>
              ))}
            </ul>
          )}
        </SectionCard>

        <SectionCard title="GST summary" description={`${rangeLabel} · ${inr(gstTotal)}`}>
          <div className="space-y-3">
            {[
              ["CGST", stats?.gst.cgst_paise ?? 0],
              ["SGST", stats?.gst.sgst_paise ?? 0],
              ["IGST", stats?.gst.igst_paise ?? 0],
            ].map(([label, value]) => (
              <div key={label as string} className="flex items-center justify-between text-[12px]">
                <span className="text-crm-muted">{label}</span>
                <span className="tabular font-medium text-crm-text">{inr(value as number)}</span>
              </div>
            ))}
            <div className="border-t border-crm-line pt-3">
              <div className="flex items-center justify-between text-[12px]">
                <span className="font-medium text-crm-text">Taxable value</span>
                <span className="tabular font-semibold text-crm-text">{inr(stats?.gst.taxable_paise ?? 0)}</span>
              </div>
            </div>
            <Link href="/reports" className="inline-flex text-[11px] font-medium text-vermillion hover:underline">
              Export GST data →
            </Link>
          </div>
        </SectionCard>
      </div>

      <SectionCard title="Operational snapshot" description="What needs attention right now">
        <div className="grid gap-3 sm:grid-cols-4">
          <div className="rounded-md border border-crm-line px-3 py-3">
            <p className="text-[11px] text-crm-muted">Low stock</p>
            <p className="mt-1 text-[18px] font-semibold text-crm-text">{kpis?.low_stock ?? 0} items</p>
            <Link href="/stock" className="mt-1 inline-flex text-[11px] text-vermillion hover:underline">Open inventory →</Link>
          </div>
          <div className="rounded-md border border-crm-line px-3 py-3">
            <p className="text-[11px] text-crm-muted">Unpaid bills</p>
            <p className="mt-1 text-[18px] font-semibold text-crm-text">{kpis?.unpaid_bills ?? 0}</p>
            <Link href="/invoices" className="mt-1 inline-flex text-[11px] text-vermillion hover:underline">Open bills →</Link>
          </div>
          <div className="rounded-md border border-crm-line px-3 py-3">
            <p className="text-[11px] text-crm-muted">Average bill</p>
            <p className="mt-1 text-[18px] font-semibold text-crm-text">{loading ? "—" : inr(averageBill)}</p>
            <span className="mt-1 inline-flex items-center gap-1 text-[11px] text-crm-muted"><TrendingUp className="h-3 w-3" /> in range</span>
          </div>
          <div className="rounded-md border border-crm-line px-3 py-3">
            <p className="text-[11px] text-crm-muted">Repeat customers</p>
            <p className="mt-1 text-[18px] font-semibold text-crm-text">{kpis?.repeat_customers ?? 0}</p>
            <span className="mt-1 inline-flex text-[11px] text-crm-muted">{kpis?.new_customers ?? 0} new in range</span>
          </div>
        </div>
      </SectionCard>

      {!loading && (stats?.inventory.dead_stock ?? []).length > 0 ? (
        <SectionCard title="Dead stock" description="Items with no sales in the selected range" bodyClassName="p-0">
          <ul className="divide-y divide-crm-line">
            {(stats?.inventory.dead_stock ?? []).slice(0, 8).map((item) => (
              <li key={item.name} className="flex items-center justify-between gap-3 px-4 py-2.5">
                <span className="text-[12px] text-crm-text">{item.name}</span>
                <span className="tabular text-[11px] text-crm-muted">{fmtQty(item.qty)} {item.unit}</span>
              </li>
            ))}
          </ul>
        </SectionCard>
      ) : null}
    </div>
  );
}
