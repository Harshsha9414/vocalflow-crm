"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { ArrowDownRight, ArrowUpRight, Package, Trash2 } from "lucide-react";
import { api, ApiError, destination, getMe, type Item, type Me, type StockMovement } from "@/lib/api";
import { inr, qty as fmtQty } from "@/lib/format";
import { EmptyState, KpiCard, PageHeader, SectionCard, StatusPill } from "@/components/crm/ui";
import { useVoicePageContext } from "@/lib/voice-context";

export default function ItemPage() {
  const router = useRouter();
  const params = useParams<{ id: string }>();
  const [me, setMe] = useState<Me | null>(null);
  const [item, setItem] = useState<Item | null>(null);
  const [movements, setMovements] = useState<StockMovement[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    Promise.all([getMe(), api.getItem(params.id)])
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
        setItem(res.item);
        setMovements(res.movements ?? []);
      })
      .catch(() => setError("Could not load this item."));
  }, [params.id, router]);

  useVoicePageContext({ page: "item", itemId: params.id, itemName: item?.name });

  async function deleteItem() {
    if (!item) return;
    if (!window.confirm(`Delete ${item.name} permanently? Items with bills or sales cannot be deleted.`)) return;
    setBusy(true);
    try {
      await api.deleteItem(item.id);
      router.replace("/stock");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not delete the item.");
      setBusy(false);
    }
  }

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  const low = item ? item.qty_on_hand <= item.low_stock_threshold : false;
  const value = item ? item.qty_on_hand * (item.cost_price_paise || item.sell_price_paise || 0) : 0;

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow="Inventory"
        title={item?.name ?? "Loading item…"}
        description={item ? `Tracked per ${item.unit}. Movement history is append-only.` : ""}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <button
              onClick={() => void deleteItem()}
              disabled={busy || !item}
              className="inline-flex h-8 items-center gap-1.5 rounded-md border border-rose-300 bg-white px-3 text-[12px] font-medium text-rose-700 transition hover:bg-rose-50 disabled:opacity-50"
            >
              <Trash2 className="h-3.5 w-3.5" />
              Delete
            </button>
            <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark">
              <Package className="h-3.5 w-3.5" />
              Add stock
            </Link>
          </div>
        }
      />

      <div className="grid gap-3 sm:grid-cols-4">
        <KpiCard label="On hand" value={`${fmtQty(item?.qty_on_hand ?? 0)} ${item?.unit ?? ""}`} hint={`Threshold ${fmtQty(item?.low_stock_threshold ?? 0)}`} icon={Package} />
        <KpiCard label="Stock value" value={inr(value)} hint="At cost, fallback sell" />
        <KpiCard label="Cost price" value={item?.cost_price_paise ? inr(item.cost_price_paise) : "—"} hint="Per unit" />
        <KpiCard label="Sell price" value={item?.sell_price_paise ? inr(item.sell_price_paise) : "—"} hint={`${item?.gst_rate_bp ? item.gst_rate_bp / 100 : 0}% GST`} />
      </div>

      <SectionCard title="Stock status" description="Current position">
        <div className="flex flex-wrap items-center gap-3">
          <StatusPill tone={item?.qty_on_hand === 0 ? "danger" : low ? "warn" : "good"}>
            {item?.qty_on_hand === 0 ? "Out of stock" : low ? "Low stock" : "Healthy"}
          </StatusPill>
          <span className="text-[12px] text-crm-muted">
            {item ? `${fmtQty(item.qty_on_hand)} ${item.unit} available` : ""}
          </span>
        </div>
      </SectionCard>

      <SectionCard title="Movement history" description={`${movements.length} movements`} bodyClassName="p-0">
        {movements.length === 0 ? (
          <EmptyState icon={Package} title="No movements yet" description="Add stock or sell this item to create history." />
        ) : (
          <div className="overflow-x-auto">
            <table className="crm-table w-full min-w-[620px]">
              <thead className="border-b border-crm-line bg-crm-hover/50">
                <tr>
                  <th className="px-4 py-2 text-left">Type</th>
                  <th className="px-4 py-2 text-left">Date</th>
                  <th className="px-4 py-2 text-right">Change</th>
                  <th className="px-4 py-2 text-right">Before</th>
                  <th className="px-4 py-2 text-right">After</th>
                  <th className="px-4 py-2 text-left">Reason</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-crm-line">
                {movements.map((movement) => (
                  <tr key={movement.id} className="crm-row">
                    <td className="px-4 py-2.5 capitalize text-crm-muted">{movement.type.replaceAll("_", " ")}</td>
                    <td className="px-4 py-2.5 text-crm-muted">{new Date(movement.created_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" })}</td>
                    <td className={`tabular px-4 py-2.5 text-right font-medium ${movement.qty_delta < 0 ? "text-rose-600" : "text-emerald-700"}`}>
                      <span className="inline-flex items-center gap-1">
                        {movement.qty_delta < 0 ? <ArrowDownRight className="h-3 w-3" /> : <ArrowUpRight className="h-3 w-3" />}
                        {fmtQty(Math.abs(movement.qty_delta))} {movement.unit}
                      </span>
                    </td>
                    <td className="tabular px-4 py-2.5 text-right text-crm-muted">{fmtQty(movement.qty_before)}</td>
                    <td className="tabular px-4 py-2.5 text-right text-crm-text">{fmtQty(movement.qty_after)}</td>
                    <td className="px-4 py-2.5 text-crm-muted">{movement.reason || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </SectionCard>
    </div>
  );
}
