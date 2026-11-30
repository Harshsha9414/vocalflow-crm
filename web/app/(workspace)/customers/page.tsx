"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { LayoutGrid, List, Plus, Search, Trash2, Users } from "lucide-react";
import { api, ApiError, destination, getMe, type Customer, type Me } from "@/lib/api";
import { inr } from "@/lib/format";
import { normalizeLang, translator } from "@/lib/i18n";
import { EmptyState, KpiCard, PageHeader, SectionCard, StatusPill } from "@/components/crm/ui";

type View = "table" | "board";
type Filter = "all" | "due" | "advance" | "clear";

export default function CustomersPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [customers, setCustomers] = useState<Customer[]>([]);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [view, setView] = useState<View>("table");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [deleting, setDeleting] = useState<string | null>(null);

  async function deleteCustomer(id: string, name: string) {
    if (!window.confirm(`Delete ${name} permanently? Only customers with no bills can be deleted.`)) return;
    setDeleting(id);
    try {
      await api.deleteCustomer(id);
      setCustomers((current) => current.filter((c) => c.id !== id));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not delete the customer.");
    } finally {
      setDeleting(null);
    }
  }

  useEffect(() => {
    Promise.all([getMe(), api.listCustomers()])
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
        setCustomers(res.customers ?? []);
      })
      .catch(() => setError("Could not load customers."))
      .finally(() => setLoading(false));
  }, [router]);

  const lang = normalizeLang(me?.business?.ui_language);
  const t = useMemo(() => translator(lang), [lang]);

  const due = customers.reduce((sum, customer) => sum + Math.max(0, customer.balance_paise), 0);
  const advance = customers.reduce((sum, customer) => sum + Math.max(0, -customer.balance_paise), 0);
  const repeat = customers.filter((customer) => customer.created_via !== "seed").length;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return customers.filter((customer) => {
      if (filter === "due" && customer.balance_paise <= 0) return false;
      if (filter === "advance" && customer.balance_paise >= 0) return false;
      if (filter === "clear" && customer.balance_paise !== 0) return false;
      if (!q) return true;
      return `${customer.name} ${customer.phone ?? ""}`.toLowerCase().includes(q);
    });
  }, [customers, filter, query]);

  const board = useMemo(
    () => [
      { id: "due", label: "Has dues", tone: "accent" as const, rows: filtered.filter((customer) => customer.balance_paise > 0) },
      { id: "advance", label: "Advance", tone: "good" as const, rows: filtered.filter((customer) => customer.balance_paise < 0) },
      { id: "clear", label: "Settled", tone: "neutral" as const, rows: filtered.filter((customer) => customer.balance_paise === 0) },
    ],
    [filtered],
  );

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow={t("Customers", "ग्राहक")}
        title={t("Customers", "ग्राहक")}
        description={t(
          "Every customer, their udhaar balance and how they were added.",
          "हर ग्राहक, उसका उधार और कैसे जुड़ा।",
        )}
        actions={
          <Link
            href="/voice"
            className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark"
          >
            <Plus className="h-3.5 w-3.5" />
            {t("New customer", "नया ग्राहक")}
          </Link>
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard label={t("Customers", "ग्राहक")} value={String(customers.length)} hint="In this workspace" icon={Users} />
        <KpiCard label={t("Total due", "कुल बाकी")} value={inr(due)} hint={`${customers.filter((customer) => customer.balance_paise > 0).length} customers`} />
        <KpiCard label={t("Advances", "एडवांस")} value={inr(advance)} hint="Available credit" />
        <KpiCard label={t("Added by voice", "आवाज़ से जुड़े")} value={String(repeat)} hint="Not demo records" />
      </div>

      <SectionCard
        title={t("All customers", "सारे ग्राहक")}
        description={`${filtered.length} of ${customers.length}`}
        bodyClassName="p-0"
        action={
          <div className="flex items-center gap-2">
            <div className="relative hidden sm:block">
              <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-crm-muted" />
              <input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Search name or phone…"
                className="h-7 w-44 rounded-md border border-crm-line bg-white pl-7 pr-2 text-[11px] outline-none focus:border-crm-text/30"
              />
            </div>
            <div className="flex items-center rounded-md border border-crm-line bg-white p-0.5">
              {(["all", "due", "advance", "clear"] as Filter[]).map((entry) => (
                <button
                  key={entry}
                  onClick={() => setFilter(entry)}
                  className={`h-6 rounded px-2 text-[10px] font-medium capitalize transition ${
                    filter === entry ? "bg-crm-active text-crm-text" : "text-crm-muted hover:text-crm-text"
                  }`}
                >
                  {entry === "all" ? "All" : entry[0].toUpperCase() + entry.slice(1)}
                </button>
              ))}
            </div>
            <div className="hidden items-center rounded-md border border-crm-line bg-white p-0.5 sm:flex">
              <button
                onClick={() => setView("table")}
                className={`flex h-6 w-7 items-center justify-center rounded ${view === "table" ? "bg-crm-active text-crm-text" : "text-crm-muted"}`}
                aria-label="Table view"
              >
                <List className="h-3.5 w-3.5" />
              </button>
              <button
                onClick={() => setView("board")}
                className={`flex h-6 w-7 items-center justify-center rounded ${view === "board" ? "bg-crm-active text-crm-text" : "text-crm-muted"}`}
                aria-label="Board view"
              >
                <LayoutGrid className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        }
      >
        {loading ? (
          <div className="px-4 py-10 text-center text-[12px] text-crm-muted">Loading customers…</div>
        ) : customers.length === 0 ? (
          <EmptyState icon={Users} title="No customers yet" description="Add the first customer by speaking." action={{ href: "/voice", label: "Add a customer" }} />
        ) : filtered.length === 0 ? (
          <EmptyState icon={Search} title="No matching customers" description="Try a different search or filter." />
        ) : view === "board" ? (
          <div className="grid gap-3 p-3 md:grid-cols-3">
            {board.map((column) => (
              <div key={column.id} className="rounded-md border border-crm-line bg-crm-hover/40">
                <div className="flex items-center justify-between border-b border-crm-line px-3 py-2">
                  <span className="text-[11px] font-semibold text-crm-text">{column.label}</span>
                  <StatusPill tone={column.tone}>{column.rows.length}</StatusPill>
                </div>
                <div className="space-y-2 p-2">
                  {column.rows.length === 0 ? (
                    <p className="px-1 py-4 text-center text-[10px] text-crm-muted">Nothing here.</p>
                  ) : (
                    column.rows.map((customer) => (
                      <Link key={customer.id} href={`/customers/${customer.id}`} className="block rounded-md border border-crm-line bg-white p-3 transition hover:border-vermillion/30">
                        <p className="truncate text-[12px] font-medium text-crm-text">{customer.name}</p>
                        <p className="mt-0.5 text-[10px] text-crm-muted">{customer.phone || "No phone"}</p>
                        <p className={`tabular mt-2 text-[12px] font-semibold ${customer.balance_paise > 0 ? "text-rose-600" : customer.balance_paise < 0 ? "text-emerald-700" : "text-crm-muted"}`}>
                          {customer.balance_paise === 0 ? "Settled" : inr(Math.abs(customer.balance_paise))}
                        </p>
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
              <table className="crm-table w-full min-w-[720px]">
                <thead className="border-b border-crm-line bg-crm-hover/50">
                  <tr>
                    <th className="px-4 py-2 text-left">Customer</th>
                    <th className="px-4 py-2 text-left">Last purchase</th>
                    <th className="px-4 py-2 text-right">Lifetime sales</th>
                    <th className="px-4 py-2 text-right">Balance</th>
                    <th className="px-4 py-2 text-right">Status</th>
                    <th className="px-4 py-2 text-right"><span className="sr-only">Actions</span></th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-crm-line">
                  {filtered.map((customer) => (
                    <tr key={customer.id} className="crm-row">
                      <td className="px-4 py-2.5">
                        <Link href={`/customers/${customer.id}`} className="flex items-center gap-2.5">
                          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-crm-hover text-[10px] font-semibold text-crm-text">
                            {customer.name.split(" ").slice(0, 2).map((part) => part[0]?.toUpperCase()).join("")}
                          </span>
                          <span className="min-w-0">
                            <span className="block truncate text-[12px] font-medium text-crm-text">{customer.name}</span>
                            <span className="block truncate text-[10px] text-crm-muted">{customer.phone || "No phone"}</span>
                          </span>
                        </Link>
                      </td>
                      <td className="px-4 py-2.5 text-crm-muted">{customer.last_purchase_at ? new Date(customer.last_purchase_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" }) : "—"}</td>
                      <td className="tabular px-4 py-2.5 text-right text-crm-text">{customer.lifetime_sales_paise ? inr(customer.lifetime_sales_paise) : "—"}</td>
                      <td className="tabular px-4 py-2.5 text-right font-semibold text-crm-text">{customer.balance_paise === 0 ? "—" : inr(Math.abs(customer.balance_paise))}</td>
                      <td className="px-4 py-2.5 text-right">
                        <StatusPill tone={customer.balance_paise > 0 ? "danger" : customer.balance_paise < 0 ? "good" : "neutral"}>
                          {customer.balance_paise > 0 ? "Due" : customer.balance_paise < 0 ? "Advance" : "Settled"}
                        </StatusPill>
                      </td>
                      <td className="px-4 py-2.5 text-right">
                        <button
                          onClick={() => void deleteCustomer(customer.id, customer.name)}
                          disabled={deleting === customer.id}
                          className="rounded p-1.5 text-crm-muted transition hover:bg-rose-50 hover:text-rose-600 disabled:opacity-50"
                          aria-label={`Delete ${customer.name}`}
                          title="Delete customer"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <ul className="divide-y divide-crm-line md:hidden">
              {filtered.map((customer) => (
                <li key={customer.id}>
                  <Link href={`/customers/${customer.id}`} className="flex items-center gap-3 px-4 py-3">
                    <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-crm-hover text-[10px] font-semibold text-crm-text">
                      {customer.name.split(" ").slice(0, 2).map((part) => part[0]?.toUpperCase()).join("")}
                    </span>
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[12px] font-medium text-crm-text">{customer.name}</p>
                      <p className="truncate text-[10px] text-crm-muted">{customer.phone || "No phone"}{customer.lifetime_sales_paise ? ` · ${inr(customer.lifetime_sales_paise)} lifetime` : ""}</p>
                    </div>
                    <div className="text-right">
                      <p className="tabular text-[12px] font-semibold text-crm-text">{customer.balance_paise === 0 ? "—" : inr(Math.abs(customer.balance_paise))}</p>
                      <p className="text-[10px] text-crm-muted">{customer.balance_paise > 0 ? "Due" : customer.balance_paise < 0 ? "Advance" : "Settled"}</p>
                    </div>
                  </Link>
                </li>
              ))}
            </ul>
          </>
        )}
      </SectionCard>
    </div>
  );
}
