"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Banknote, CreditCard, Landmark, ReceiptText, Search, Wallet } from "lucide-react";
import { api, destination, getMe, type Me, type Payment } from "@/lib/api";
import { inr } from "@/lib/format";
import { normalizeLang, translator } from "@/lib/i18n";
import { EmptyState, KpiCard, PageHeader, SectionCard, StatusPill } from "@/components/crm/ui";

const MODE_ICON: Record<string, typeof Wallet> = {
  cash: Banknote,
  upi: Wallet,
  bank: Landmark,
  card: CreditCard,
  cheque: ReceiptText,
};

export default function PaymentsPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [payments, setPayments] = useState<Payment[]>([]);
  const [query, setQuery] = useState("");
  const [mode, setMode] = useState("all");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [voiding, setVoiding] = useState<string | null>(null);

  async function voidPayment(id: string, label: string) {
    if (!window.confirm(`Void the ${label} payment? The dues will be restored.`)) return;
    setVoiding(id);
    try {
      await api.voidPayment(id);
      setPayments((current) => current.map((p) => (p.id === id ? { ...p, voided: true } : p)));
    } catch {
      setError("Could not void the payment.");
    } finally {
      setVoiding(null);
    }
  }

  useEffect(() => {
    Promise.all([getMe(), api.listPayments()])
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
        setPayments(res.payments ?? []);
      })
      .catch(() => setError("Could not load payments."))
      .finally(() => setLoading(false));
  }, [router]);

  const lang = normalizeLang(me?.business?.ui_language);
  const t = useMemo(() => translator(lang), [lang]);

  const total = payments.reduce((sum, payment) => sum + payment.amount_paise, 0);
  const advance = payments.reduce((sum, payment) => sum + payment.unallocated_paise, 0);
  const today = payments
    .filter((payment) => payment.received_at.slice(0, 10) === new Date().toISOString().slice(0, 10))
    .reduce((sum, payment) => sum + payment.amount_paise, 0);
  const modes = useMemo(() => {
    const map = new Map<string, { count: number; amount: number }>();
    for (const payment of payments) {
      const entry = map.get(payment.mode) ?? { count: 0, amount: 0 };
      entry.count += 1;
      entry.amount += payment.amount_paise;
      map.set(payment.mode, entry);
    }
    return Array.from(map.entries()).sort((a, b) => b[1].amount - a[1].amount);
  }, [payments]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return payments.filter((payment) => {
      if (mode !== "all" && payment.mode !== mode) return false;
      if (!q) return true;
      return `${payment.customer_name} ${payment.mode} ${payment.reference ?? ""}`.toLowerCase().includes(q);
    });
  }, [mode, payments, query]);

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow={t("Payments", "भुगतान")}
        title={t("Payments received", "मिले हुए पैसे")}
        description={t(
          "Every udhaar payment and advance, with the customer, mode and how it was applied.",
          "हर उधार भुगतान और एडवांस, ग्राहक, तरीका और कहाँ लगा।",
        )}
        actions={
          <Link
            href="/voice"
            className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark"
          >
            <Wallet className="h-3.5 w-3.5" />
            {t("Record payment", "भुगतान जोड़िए")}
          </Link>
        }
      />

      <div className="grid gap-3 sm:grid-cols-3">
        <KpiCard label={t("Received today", "आज मिला")} value={inr(today)} hint={`${payments.length} total payments`} icon={Banknote} />
        <KpiCard label={t("Total received", "कुल मिला")} value={inr(total)} hint="All recorded payments" icon={Wallet} />
        <KpiCard label={t("Kept as advance", "एडवांस")} value={inr(advance)} hint="Unapplied overpayment" icon={CreditCard} />
      </div>

      <div className="grid gap-3 xl:grid-cols-[1fr_280px]">
        <SectionCard
          title={t("Payment ledger", "भुगतान खाता")}
          description={`${filtered.length} of ${payments.length} payments`}
          bodyClassName="p-0"
          action={
            <div className="flex items-center gap-2">
              <div className="relative hidden sm:block">
                <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-crm-muted" />
                <input
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="Search customer…"
                  className="h-7 w-40 rounded-md border border-crm-line bg-white pl-7 pr-2 text-[11px] outline-none focus:border-crm-text/30"
                />
              </div>
              <select
                value={mode}
                onChange={(event) => setMode(event.target.value)}
                className="h-7 rounded-md border border-crm-line bg-white px-2 text-[11px] text-crm-text outline-none"
                aria-label="Payment mode"
              >
                <option value="all">All modes</option>
                {modes.map(([name]) => (
                  <option key={name} value={name}>{name}</option>
                ))}
              </select>
            </div>
          }
        >
          {loading ? (
            <div className="px-4 py-10 text-center text-[12px] text-crm-muted">Loading payments…</div>
          ) : filtered.length === 0 ? (
            <EmptyState
              icon={Wallet}
              title="No payments yet"
              description="Say “Ramesh ne 500 jama kiye” or record a payment from a customer page."
              action={{ href: "/voice", label: "Record a payment" }}
            />
          ) : (
            <>
              <div className="hidden overflow-x-auto md:block">
                <table className="crm-table w-full min-w-[640px]">
                  <thead className="border-b border-crm-line bg-crm-hover/50">
                    <tr>
                      <th className="px-4 py-2 text-left">Customer</th>
                      <th className="px-4 py-2 text-left">Mode</th>
                      <th className="px-4 py-2 text-left">Applied</th>
                      <th className="px-4 py-2 text-right">Amount</th>
                      <th className="px-4 py-2 text-right">Date</th>
                      <th className="px-4 py-2 text-right">Status</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-crm-line">
                    {filtered.map((payment) => {
                      const Icon = MODE_ICON[payment.mode] ?? Wallet;
                      return (
                        <tr key={payment.id} className="crm-row">
                          <td className="px-4 py-2.5">
                            <Link href={`/customers/${payment.customer_id}`} className="font-medium text-crm-text hover:underline">
                              {payment.customer_name}
                            </Link>
                          </td>
                          <td className="px-4 py-2.5">
                            <span className="inline-flex items-center gap-1.5 text-crm-muted">
                              <Icon className="h-3.5 w-3.5" />
                              {payment.mode}
                            </span>
                          </td>
                          <td className="px-4 py-2.5 text-crm-muted">
                            {payment.allocation_count > 0 ? `${payment.allocation_count} bill${payment.allocation_count === 1 ? "" : "s"}` : "Advance"}
                          </td>
                          <td className="tabular px-4 py-2.5 text-right font-semibold text-crm-text">{inr(payment.amount_paise)}</td>
                          <td className="px-4 py-2.5 text-right text-crm-muted">
                            {new Date(payment.received_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" })}
                          </td>
                          <td className="px-4 py-2.5 text-right">
                            {payment.voided ? (
                              <StatusPill tone="neutral">Void</StatusPill>
                            ) : (
                              <button
                                onClick={() => void voidPayment(payment.id, `${payment.customer_name} ${inr(payment.amount_paise)}`)}
                                disabled={voiding === payment.id}
                                className="text-[11px] font-medium text-rose-700 hover:underline disabled:opacity-50"
                              >
                                {voiding === payment.id ? "Voiding…" : "Void"}
                              </button>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
              <ul className="divide-y divide-crm-line md:hidden">
                {filtered.map((payment) => (
                  <li key={payment.id} className="px-4 py-3">
                    <div className="flex items-center justify-between gap-3">
                      <Link href={`/customers/${payment.customer_id}`} className="truncate text-[13px] font-medium text-crm-text">
                        {payment.customer_name}
                      </Link>
                      <span className="tabular text-[13px] font-semibold text-crm-text">{inr(payment.amount_paise)}</span>
                    </div>
                    <div className="mt-1 flex items-center justify-between text-[11px] text-crm-muted">
                      <span className="capitalize">{payment.mode} · {payment.allocation_count > 0 ? `${payment.allocation_count} bills` : "Advance"}</span>
                      <span>{new Date(payment.received_at).toLocaleDateString("en-IN", { day: "numeric", month: "short" })}</span>
                    </div>
                    {payment.voided ? (
                      <p className="mt-1 text-[11px] font-medium text-crm-muted">Voided</p>
                    ) : (
                      <button
                        onClick={() => void voidPayment(payment.id, `${payment.customer_name} ${inr(payment.amount_paise)}`)}
                        disabled={voiding === payment.id}
                        className="mt-1 text-[11px] font-medium text-rose-700 hover:underline disabled:opacity-50"
                      >
                        {voiding === payment.id ? "Voiding…" : "Void payment"}
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            </>
          )}
        </SectionCard>

        <SectionCard title="By mode" description="Share of collected value">
          {modes.length === 0 ? (
            <p className="text-[12px] text-crm-muted">No payments yet.</p>
          ) : (
            <div className="space-y-3">
              {modes.map(([name, entry]) => (
                <div key={name}>
                  <div className="mb-1 flex items-center justify-between text-[11px]">
                    <span className="capitalize text-crm-muted">{name}</span>
                    <span className="tabular font-medium text-crm-text">{inr(entry.amount)}</span>
                  </div>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-crm-hover">
                    <div className="h-full rounded-full bg-vermillion" style={{ width: `${total > 0 ? (entry.amount / total) * 100 : 0}%` }} />
                  </div>
                  <p className="mt-0.5 text-[10px] text-crm-muted">{entry.count} payment{entry.count === 1 ? "" : "s"}</p>
                </div>
              ))}
            </div>
          )}
          <div className="mt-4 rounded-md bg-crm-hover px-3 py-2 text-[11px] leading-relaxed text-crm-muted">
            <StatusPill tone="good">Ledger-backed</StatusPill>
            <p className="mt-2">A payment is allocated oldest bill first. Extra money becomes an advance; the ledger stays the balance source.</p>
          </div>
        </SectionCard>
      </div>
    </div>
  );
}
