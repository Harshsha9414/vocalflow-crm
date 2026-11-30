"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { LayoutGrid, List, Plus, Receipt, Search } from "lucide-react";
import { api, destination, getMe, type Invoice, type Me } from "@/lib/api";
import { inr, invoiceDue } from "@/lib/format";
import { normalizeLang, translator } from "@/lib/i18n";
import { EmptyState, KpiCard, PageHeader, SectionCard, StatusPill } from "@/components/crm/ui";

type View = "table" | "board";
type Filter = "all" | "unpaid" | "partial" | "paid" | "void";

const STATUS: Record<string, { label: string; tone: "neutral" | "good" | "warn" | "danger" | "accent" }> = {
  unpaid: { label: "Unpaid", tone: "danger" },
  partial: { label: "Part paid", tone: "warn" },
  paid: { label: "Paid", tone: "good" },
  void: { label: "Void", tone: "neutral" },
};

export default function InvoicesPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [invoices, setInvoices] = useState<Invoice[]>([]);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [view, setView] = useState<View>("table");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    Promise.all([getMe(), api.listInvoices()])
      .then(([m, res]) => {
        if (!m) {
          router.replace("/login");
          return;
        }
        if (m.onboarding.required) {
          router.replace(destination(m));
          return;
        }
        setMe(m);
        setInvoices(res.invoices ?? []);
      })
      .catch(() => setError("Could not load bills."))
      .finally(() => setLoading(false));
  }, [router]);

  const lang = normalizeLang(me?.business?.ui_language);
  const t = useMemo(() => translator(lang), [lang]);

  const billed = invoices.reduce((sum, invoice) => sum + invoice.total_paise, 0);
  const paid = invoices.reduce((sum, invoice) => sum + invoice.paid_paise, 0);
  const due = invoices.reduce((sum, invoice) => sum + invoiceDue(invoice), 0);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return invoices.filter((invoice) => {
      if (filter !== "all" && invoice.status !== filter) return false;
      if (!q) return true;
      return `${invoice.number} ${invoice.customer_snapshot?.name ?? ""} ${invoice.status}`.toLowerCase().includes(q);
    });
  }, [filter, invoices, query]);

  const board = useMemo(
    () =>
      (["unpaid", "partial", "paid", "void"] as Filter[]).map((status) => ({
        status,
        label: STATUS[status]?.label ?? status,
        rows: filtered.filter((invoice) => invoice.status === status),
      })),
    [filtered],
  );

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow={t("Bills", "बिल")}
        title={t("Bills", "बिल")}
        description={t(
          "Every GST bill, what was paid and what is still due.",
          "हर GST बिल, कितना मिला और कितना बाकी।",
        )}
        actions={
          <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark">
            <Plus className="h-3.5 w-3.5" />
            {t("New bill", "नया बिल")}
          </Link>
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard label="Bills" value={String(invoices.length)} hint={`${invoices.filter((invoice) => invoice.status !== "void").length} active`} icon={Receipt} />
        <KpiCard label="Billed" value={inr(billed)} hint="All time" />
        <KpiCard label="Paid" value={inr(paid)} hint="Against those bills" />
        <KpiCard label="Still due" value={inr(due)} hint={`${invoices.filter((invoice) => invoiceDue(invoice) > 0).length} bills`} />
      </div>

      <SectionCard
        title={t("All bills", "सारे बिल")}
        description={`${filtered.length} of ${invoices.length}`}
        bodyClassName="p-0"
        action={
          <div className="flex items-center gap-2">
            <div className="relative hidden sm:block">
              <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-crm-muted" />
              <input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Search bill or customer…"
                className="h-7 w-44 rounded-md border border-crm-line bg-white pl-7 pr-2 text-[11px] outline-none focus:border-crm-text/30"
              />
            </div>
            <div className="flex items-center rounded-md border border-crm-line bg-white p-0.5">
              {(["all", "unpaid", "partial", "paid", "void"] as Filter[]).map((entry) => (
                <button
                  key={entry}
                  onClick={() => setFilter(entry)}
                  className={`h-6 rounded px-2 text-[10px] font-medium capitalize transition ${
                    filter === entry ? "bg-crm-active text-crm-text" : "text-crm-muted hover:text-crm-text"
                  }`}
                >
                  {entry === "all" ? "All" : entry === "partial" ? "Part paid" : entry[0].toUpperCase() + entry.slice(1)}
                </button>
              ))}
            </div>
            <div className="hidden items-center rounded-md border border-crm-line bg-white p-0.5 sm:flex">
              <button onClick={() => setView("table")} className={`flex h-6 w-7 items-center justify-center rounded ${view === "table" ? "bg-crm-active text-crm-text" : "text-crm-muted"}`} aria-label="Table view">
                <List className="h-3.5 w-3.5" />
              </button>
              <button onClick={() => setView("board")} className={`flex h-6 w-7 items-center justify-center rounded ${view === "board" ? "bg-crm-active text-crm-text" : "text-crm-muted"}`} aria-label="Board view">
                <LayoutGrid className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        }
      >
        {loading ? (
          <div className="px-4 py-10 text-center text-[12px] text-crm-muted">Loading bills…</div>
        ) : invoices.length === 0 ? (
          <EmptyState icon={Receipt} title="No bills yet" description="Make the first bill by speaking." action={{ href: "/voice", label: "Make a bill" }} />
        ) : filtered.length === 0 ? (
          <EmptyState icon={Search} title="No matching bills" description="Try a different search or filter." />
        ) : view === "board" ? (
          <div className="grid gap-3 p-3 md:grid-cols-2 xl:grid-cols-4">
            {board.map((column) => (
              <div key={column.status} className="rounded-md border border-crm-line bg-crm-hover/40">
                <div className="flex items-center justify-between border-b border-crm-line px-3 py-2">
                  <span className="text-[11px] font-semibold text-crm-text">{column.label}</span>
                  <StatusPill tone={STATUS[column.status]?.tone ?? "neutral"}>{column.rows.length}</StatusPill>
                </div>
                <div className="space-y-2 p-2">
                  {column.rows.length === 0 ? (
                    <p className="px-1 py-4 text-center text-[10px] text-crm-muted">Nothing here.</p>
                  ) : (
                    column.rows.map((invoice) => (
                      <Link key={invoice.id} href={`/invoices/${invoice.id}`} className="block rounded-md border border-crm-line bg-white p-3 transition hover:border-vermillion/30">
                        <p className="truncate text-[12px] font-medium text-crm-text">{invoice.number}</p>
                        <p className="mt-0.5 truncate text-[10px] text-crm-muted">{invoice.customer_snapshot?.name || "Cash Customer"}</p>
                        <p className="tabular mt-2 text-[12px] font-semibold text-crm-text">{inr(invoice.total_paise)}</p>
                        <p className="text-[10px] text-crm-muted">{new Date(invoice.issued_at).toLocaleDateString("en-IN", { day: "numeric", month: "short" })}</p>
                      </Link>
                    ))
                  )}
                </div>
              </div>
            ))}
          </div>
        ) : (
          <>
            <div className="hidden overflow-x-auto md:block">
              <table className="crm-table w-full min-w-[780px]">
                <thead className="border-b border-crm-line bg-crm-hover/50">
                  <tr>
                    <th className="px-4 py-2 text-left">Bill</th>
                    <th className="px-4 py-2 text-left">Customer</th>
                    <th className="px-4 py-2 text-left">Issued</th>
                    <th className="px-4 py-2 text-right">Total</th>
                    <th className="px-4 py-2 text-right">Paid</th>
                    <th className="px-4 py-2 text-right">Due</th>
                    <th className="px-4 py-2 text-right">Status</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-crm-line">
                  {filtered.map((invoice) => {
                    const status = STATUS[invoice.status] ?? { label: invoice.status, tone: "neutral" as const };
                    return (
                      <tr key={invoice.id} className="crm-row">
                        <td className="px-4 py-2.5">
                          <Link href={`/invoices/${invoice.id}`} className="text-[12px] font-medium text-crm-text hover:underline">{invoice.number}</Link>
                        </td>
                        <td className="px-4 py-2.5 text-crm-muted">{invoice.customer_snapshot?.name || (invoice.is_walkin ? "Cash Customer" : "Customer")}</td>
                        <td className="px-4 py-2.5 text-crm-muted">{new Date(invoice.issued_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" })}</td>
                        <td className="tabular px-4 py-2.5 text-right font-medium text-crm-text">{inr(invoice.total_paise)}</td>
                        <td className="tabular px-4 py-2.5 text-right text-crm-muted">{inr(invoice.paid_paise)}</td>
                        <td className="tabular px-4 py-2.5 text-right font-medium text-crm-text">{invoiceDue(invoice) > 0 ? inr(invoiceDue(invoice)) : "—"}</td>
                        <td className="px-4 py-2.5 text-right"><StatusPill tone={status.tone}>{status.label}</StatusPill></td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <ul className="divide-y divide-crm-line md:hidden">
              {filtered.map((invoice) => {
                const status = STATUS[invoice.status] ?? { label: invoice.status, tone: "neutral" as const };
                return (
                  <li key={invoice.id}>
                    <Link href={`/invoices/${invoice.id}`} className="block px-4 py-3">
                      <div className="flex items-center justify-between gap-3">
                        <p className="text-[12px] font-medium text-crm-text">{invoice.number}</p>
                        <StatusPill tone={status.tone}>{status.label}</StatusPill>
                      </div>
                      <div className="mt-1 flex items-center justify-between text-[11px] text-crm-muted">
                        <span className="truncate">{invoice.customer_snapshot?.name || "Cash Customer"}</span>
                        <span className="tabular font-medium text-crm-text">{inr(invoice.total_paise)}</span>
                      </div>
                    </Link>
                  </li>
                );
              })}
            </ul>
          </>
        )}
      </SectionCard>
    </div>
  );
}
