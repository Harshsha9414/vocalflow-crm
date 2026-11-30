"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { AlertTriangle, Boxes, Package, Plus, Search, Trash2 } from "lucide-react";
import { api, ApiError, destination, getMe, type Item, type Me } from "@/lib/api";
import { inr, qty as fmtQty } from "@/lib/format";
import { normalizeLang, translator } from "@/lib/i18n";
import { EmptyState, KpiCard, PageHeader, SectionCard, StatusPill } from "@/components/crm/ui";

type Filter = "all" | "low" | "out" | "healthy";

export default function StockPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [items, setItems] = useState<Item[]>([]);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [deleting, setDeleting] = useState<string | null>(null);

  async function deleteItem(id: string, name: string) {
    if (!window.confirm(`Delete ${name} permanently? Items with bills or sales cannot be deleted.`)) return;
    setDeleting(id);
    try {
      await api.deleteItem(id);
      setItems((current) => current.filter((item) => item.id !== id));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not delete the item.");
    } finally {
      setDeleting(null);
    }
  }

  useEffect(() => {
    Promise.all([getMe(), api.listItems()])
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
        setItems(res.items ?? []);
      })
      .catch(() => setError("Could not load inventory."))
      .finally(() => setLoading(false));
  }, [router]);

  const lang = normalizeLang(me?.business?.ui_language);
  const t = useMemo(() => translator(lang), [lang]);

  const value = items.reduce((sum, item) => sum + item.qty_on_hand * (item.cost_price_paise || item.sell_price_paise || 0), 0);
  const low = items.filter((item) => item.qty_on_hand > 0 && item.qty_on_hand <= item.low_stock_threshold);
  const out = items.filter((item) => item.qty_on_hand <= 0);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return items.filter((item) => {
      if (filter === "low" && !(item.qty_on_hand > 0 && item.qty_on_hand <= item.low_stock_threshold)) return false;
      if (filter === "out" && item.qty_on_hand > 0) return false;
      if (filter === "healthy" && item.qty_on_hand <= item.low_stock_threshold) return false;
      if (!q) return true;
      return item.name.toLowerCase().includes(q);
    });
  }, [filter, items, query]);

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow={t("Inventory", "स्टॉक")}
        title={t("Inventory", "स्टॉक")}
        description={t(
          "Quantity, value and GST for every item. Low-stock items are flagged automatically.",
          "हर आइटम की मात्रा, कीमत और GST। कम स्टॉक अपने आप चिह्नित होता है।",
        )}
        actions={
          <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark">
            <Plus className="h-3.5 w-3.5" />
            {t("Add stock", "स्टॉक जोड़िए")}
          </Link>
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard label="Items" value={String(items.length)} hint={`${filtered.length} shown`} icon={Boxes} />
        <KpiCard label="Stock value" value={inr(value)} hint="At cost, fallback sell price" icon={Package} />
        <KpiCard label="Low stock" value={String(low.length)} hint="Below threshold" icon={AlertTriangle} />
        <KpiCard label="Out of stock" value={String(out.length)} hint="Needs a purchase" icon={AlertTriangle} />
      </div>

      <SectionCard
        title={t("Stock items", "स्टॉक आइटम")}
        description={`${filtered.length} of ${items.length}`}
        bodyClassName="p-0"
        action={
          <div className="flex items-center gap-2">
            <div className="relative hidden sm:block">
              <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-crm-muted" />
              <input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Search item…"
                className="h-7 w-40 rounded-md border border-crm-line bg-white pl-7 pr-2 text-[11px] outline-none focus:border-crm-text/30"
              />
            </div>
            <div className="flex items-center rounded-md border border-crm-line bg-white p-0.5">
              {(["all", "low", "out", "healthy"] as Filter[]).map((entry) => (
                <button
                  key={entry}
                  onClick={() => setFilter(entry)}
                  className={`h-6 rounded px-2 text-[10px] font-medium capitalize transition ${
                    filter === entry ? "bg-crm-active text-crm-text" : "text-crm-muted hover:text-crm-text"
                  }`}
                >
                  {entry[0].toUpperCase() + entry.slice(1)}
                </button>
              ))}
            </div>
          </div>
        }
      >
        {loading ? (
          <div className="px-4 py-10 text-center text-[12px] text-crm-muted">Loading inventory…</div>
        ) : items.length === 0 ? (
          <EmptyState icon={Package} title="Stock is empty" description="Add the first item by speaking." action={{ href: "/voice", label: "Add stock" }} />
        ) : filtered.length === 0 ? (
          <EmptyState icon={Search} title="No matching items" description="Try a different search or filter." />
        ) : (
          <>
            <div className="hidden overflow-x-auto md:block">
              <table className="crm-table w-full min-w-[760px]">
                <thead className="border-b border-crm-line bg-crm-hover/50">
                  <tr>
                    <th className="px-4 py-2 text-left">Item</th>
                    <th className="px-4 py-2 text-right">On hand</th>
                    <th className="px-4 py-2 text-right">Cost</th>
                    <th className="px-4 py-2 text-right">Sell</th>
                    <th className="px-4 py-2 text-right">Value</th>
                    <th className="px-4 py-2 text-right">GST</th>
                    <th className="px-4 py-2 text-right">Status</th>
                    <th className="px-4 py-2 text-right"><span className="sr-only">Actions</span></th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-crm-line">
                  {filtered.map((item) => {
                    const isLow = item.qty_on_hand <= item.low_stock_threshold;
                    return (
                      <tr key={item.id} className="crm-row">
                        <td className="px-4 py-2.5">
                          <Link href={`/stock/${item.id}`} className="text-[12px] font-medium text-crm-text hover:underline">{item.name}</Link>
                          <p className="text-[10px] text-crm-muted">per {item.unit}</p>
                        </td>
                        <td className="tabular px-4 py-2.5 text-right font-semibold text-crm-text">{fmtQty(item.qty_on_hand)} <span className="text-[10px] font-normal text-crm-muted">{item.unit}</span></td>
                        <td className="tabular px-4 py-2.5 text-right text-crm-muted">{item.cost_price_paise ? inr(item.cost_price_paise) : "—"}</td>
                        <td className="tabular px-4 py-2.5 text-right text-crm-muted">{item.sell_price_paise ? inr(item.sell_price_paise) : "—"}</td>
                        <td className="tabular px-4 py-2.5 text-right font-medium text-crm-text">{inr(item.qty_on_hand * (item.cost_price_paise || item.sell_price_paise || 0))}</td>
                        <td className="px-4 py-2.5 text-right text-crm-muted">{item.gst_rate_bp ? `${item.gst_rate_bp / 100}%` : "0%"}</td>
                        <td className="px-4 py-2.5 text-right">
                          <StatusPill tone={item.qty_on_hand <= 0 ? "danger" : isLow ? "warn" : "good"}>
                            {item.qty_on_hand <= 0 ? "Out" : isLow ? "Low" : "Healthy"}
                          </StatusPill>
                        </td>
                        <td className="px-4 py-2.5 text-right">
                          <button
                            onClick={() => void deleteItem(item.id, item.name)}
                            disabled={deleting === item.id}
                            className="rounded p-1.5 text-crm-muted transition hover:bg-rose-50 hover:text-rose-600 disabled:opacity-50"
                            aria-label={`Delete ${item.name}`}
                            title="Delete item"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <ul className="divide-y divide-crm-line md:hidden">
              {filtered.map((item) => {
                const isLow = item.qty_on_hand <= item.low_stock_threshold;
                return (
                  <li key={item.id} className="px-4 py-3">
                    <div className="flex items-center justify-between gap-3">
                      <Link href={`/stock/${item.id}`} className="truncate text-[12px] font-medium text-crm-text">{item.name}</Link>
                      <StatusPill tone={item.qty_on_hand <= 0 ? "danger" : isLow ? "warn" : "good"}>
                        {item.qty_on_hand <= 0 ? "Out" : isLow ? "Low" : "Healthy"}
                      </StatusPill>
                    </div>
                    <div className="mt-1 flex items-center justify-between text-[11px] text-crm-muted">
                      <span>{fmtQty(item.qty_on_hand)} {item.unit} · {inr(item.qty_on_hand * (item.cost_price_paise || item.sell_price_paise || 0))}</span>
                      <span>{item.gst_rate_bp ? `${item.gst_rate_bp / 100}% GST` : "0% GST"}</span>
                    </div>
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
