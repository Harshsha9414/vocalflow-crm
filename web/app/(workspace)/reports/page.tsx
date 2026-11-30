"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Download, FileSpreadsheet, Package, Sparkles, Users } from "lucide-react";
import { api, apiBase, ApiError, getMe, type Item, type SalesSummary } from "@/lib/api";
import { inr, qty as fmtQty } from "@/lib/format";
import { EmptyState, KpiCard, PageHeader, SectionCard, StatusPill } from "@/components/crm/ui";

const EXPORTS = [
  { path: "/v1/export/customers.csv", filename: "vocalflow-customers.csv", label: "Customers", exportName: "Customers CSV", description: "Names, phones, balances", icon: Users },
  { path: "/v1/export/items.csv", filename: "vocalflow-items.csv", label: "Stock items", exportName: "Stock CSV", description: "Quantity, prices, GST", icon: Package },
  { path: "/v1/export/invoices.csv", filename: "vocalflow-invoices.csv", label: "Bills", exportName: "Bills CSV", description: "Numbers, customers, totals", icon: FileSpreadsheet },
];

export default function ReportsPage() {
  const router = useRouter();
  const [today, setToday] = useState<SalesSummary | null>(null);
  const [month, setMonth] = useState<SalesSummary | null>(null);
  const [low, setLow] = useState<Item[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const [t, m, l] = await Promise.all([api.salesSummary("today"), api.salesSummary("month"), api.lowStock()]);
      setToday(t);
      setMonth(m);
      setLow(l.items ?? []);
    } catch {
      setError("Could not load reports.");
    }
  }, []);

  useEffect(() => {
    getMe()
      .then((me) => {
        if (!me) {
          router.replace("/login");
          return;
        }
        if (me.onboarding.required) {
          router.replace("/onboarding");
          return;
        }
        return load();
      })
      .catch((err) => {
        if (err instanceof ApiError && err.status === 401) router.replace("/login");
      });
  }, [router, load]);

  async function download(path: string, filename: string) {
    setError(null);
    try {
      const res = await fetch(`${apiBase}${path}`, { credentials: "include" });
      if (!res.ok) throw new Error("download");
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      a.click();
      URL.revokeObjectURL(url);
    } catch {
      setError("Could not download the file.");
    }
  }

  async function seed() {
    setBusy(true);
    setError(null);
    try {
      const result = await api.seedDemo();
      setMessage(`Demo data added — ${result.items} items, ${result.customers} customers.`);
      await load();
    } catch {
      setError("Could not add demo data.");
    } finally {
      setBusy(false);
    }
  }

  async function purge() {
    if (!window.confirm("Demo records will be removed. Real records are untouched. Continue?")) return;
    setBusy(true);
    setError(null);
    try {
      await api.purgeDemo();
      setMessage("Demo data removed.");
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not remove demo data.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow="Reports"
        title="Reports & exports"
        description="Take the books into Excel, review what is low, or load a twelve-month demo."
        actions={
          <Link href="/analytics" className="inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">
            Open analytics →
          </Link>
        }
      />

      {error ? <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div> : null}
      {message ? <div className="rounded-lg border border-emerald-200 bg-emerald-50 px-4 py-3 text-[13px] text-emerald-800">{message}</div> : null}

      <div className="grid gap-3 sm:grid-cols-3">
        <KpiCard label="Sales today" value={inr(today?.total_paise ?? 0)} hint={`${today?.count ?? 0} bills`} />
        <KpiCard label="Sales this month" value={inr(month?.total_paise ?? 0)} hint={`${month?.count ?? 0} bills`} />
        <KpiCard label="Low stock" value={String(low?.length ?? 0)} hint="Items below threshold" icon={Package} />
      </div>

      <div className="grid gap-3 lg:grid-cols-[1.3fr_1fr]">
        <SectionCard title="Export to Excel" description="CSV files open in Excel and keep Indian names intact." bodyClassName="p-0">
          <ul className="divide-y divide-crm-line">
            {EXPORTS.map((entry) => {
              const Icon = entry.icon;
              return (
                <li key={entry.path} className="flex items-center gap-3 px-4 py-3">
                  <span className="flex h-8 w-8 items-center justify-center rounded-md bg-crm-hover text-crm-muted">
                    <Icon className="h-4 w-4" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="text-[12px] font-medium text-crm-text">{entry.label}</p>
                    <p className="text-[10px] text-crm-muted">{entry.description}</p>
                  </div>
                  <button
                    onClick={() => void download(entry.path, entry.filename)}
                    className="inline-flex h-7 items-center gap-1 rounded-md border border-crm-line bg-white px-2 text-[11px] font-medium text-crm-text transition hover:bg-crm-hover"
                  >
                    <Download className="h-3 w-3" /> {entry.exportName}
                  </button>
                </li>
              );
            })}
          </ul>
        </SectionCard>

        <SectionCard title="Running low" description="Reorder before the next sale" bodyClassName="p-0" action={<Link href="/stock" className="text-[11px] font-medium text-vermillion hover:underline">Inventory →</Link>}>
          {low && low.length > 0 ? (
            <ul className="divide-y divide-crm-line">
              {low.slice(0, 7).map((item) => (
                <li key={item.id} className="flex items-center justify-between gap-3 px-4 py-2.5">
                  <div className="min-w-0">
                    <p className="truncate text-[12px] font-medium text-crm-text">{item.name}</p>
                    <p className="text-[10px] text-crm-muted">Threshold {fmtQty(item.low_stock_threshold)} {item.unit}</p>
                  </div>
                  <StatusPill tone="warn">{fmtQty(item.qty_on_hand)} {item.unit}</StatusPill>
                </li>
              ))}
            </ul>
          ) : (
            <EmptyState icon={Package} title="Nothing is low" description="Stock levels look healthy." />
          )}
        </SectionCard>
      </div>

      <SectionCard title="Demo workspace" description="Twelve months of realistic bills and payments for a pitch or a fresh walkthrough.">
        <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-vermillion/10 text-vermillion">
              <Sparkles className="h-4 w-4" />
            </span>
            <div>
              <p className="text-[12px] font-medium text-crm-text">12 items · 7 customers · 63 bills · 52 payments</p>
              <p className="mt-0.5 max-w-xl text-[11px] leading-relaxed text-crm-muted">
                Demo records are tagged and removable in one action. Real records are never touched. The seed also creates stock movements, ledger entries and customer notes.
              </p>
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap gap-2">
            <button onClick={() => void seed()} disabled={busy} className="inline-flex h-8 items-center rounded-md bg-crm-text px-3 text-[12px] font-medium text-white transition hover:bg-black disabled:opacity-60">
              {busy ? "Adding…" : "Add demo data"}
            </button>
            <button onClick={() => void purge()} disabled={busy} className="inline-flex h-8 items-center rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover disabled:opacity-60">
              Remove demo
            </button>
          </div>
        </div>
      </SectionCard>
    </div>
  );
}
