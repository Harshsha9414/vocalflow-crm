"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import {
  ArrowLeft,
  Download,
  Mic,
  Printer,
  Receipt,
  Trash2,
  Wallet,
} from "lucide-react";
import { api, apiBase, ApiError, getMe, type Business, type Invoice, type Payment } from "@/lib/api";
import { inr, invoiceDue, qty as fmtQty } from "@/lib/format";
import { downloadPdf } from "@/lib/pdf";
import { EmptyState, KpiCard, SectionCard, StatusPill } from "@/components/crm/ui";
import { useVoicePageContext } from "@/lib/voice-context";

const STATUS_TONE: Record<string, "neutral" | "good" | "warn" | "danger" | "accent"> = {
  paid: "good",
  partial: "warn",
  unpaid: "danger",
  void: "neutral",
};

export default function InvoiceRecordPage() {
  const router = useRouter();
  const params = useParams<{ id: string }>();
  const id = Array.isArray(params.id) ? params.id[0] : params.id;

  const [invoice, setInvoice] = useState<Invoice | null>(null);
  const [business, setBusiness] = useState<Business | null>(null);
  const [payments, setPayments] = useState<Payment[]>([]);
  const [qr, setQr] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const sheetRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!id) return;
    Promise.all([getMe(), api.getInvoice(id), api.listPayments()])
      .then(([me, inv, allPayments]) => {
        if (!me) {
          router.replace("/login");
          return;
        }
        setBusiness(me.business);
        setInvoice(inv);
        setPayments((allPayments.payments ?? []).filter((payment) => payment.allocations.some((allocation) => allocation.invoice_id === id)));
      })
      .catch((err) => {
        if (err instanceof ApiError && err.status === 401) router.replace("/login");
        else if (err instanceof ApiError && err.status === 404) setError("Bill not found.");
        else setError("Could not load the bill.");
      });
  }, [id, router]);

  useEffect(() => {
    if (!invoice) return;
    let objectURL: string | null = null;
    let cancelled = false;
    (async () => {
      try {
        const res = await fetch(`${apiBase}/v1/invoices/${invoice.id}/qr.png`, { credentials: "include" });
        if (!res.ok) return;
        const blob = await res.blob();
        if (cancelled) return;
        objectURL = URL.createObjectURL(blob);
        setQr(objectURL);
      } catch {
        /* no QR is fine */
      }
    })();
    return () => {
      cancelled = true;
      if (objectURL) URL.revokeObjectURL(objectURL);
    };
  }, [invoice]);

  useVoicePageContext({
    page: "invoice",
    invoiceId: id,
    customerId: invoice?.customer_id,
    customerName: invoice?.customer_snapshot.name,
  });

  async function downloadPdfFile() {
    if (!sheetRef.current || !invoice) return;
    setBusy(true);
    try {
      await downloadPdf(sheetRef.current, `${invoice.number.replace(/\//g, "-")}.pdf`);
    } catch {
      setError("Could not generate the PDF. Try Print instead.");
    } finally {
      setBusy(false);
    }
  }

  async function voidInvoice() {
    if (!invoice) return;
    if (!window.confirm("This bill will be voided and its stock restored. Continue?")) return;
    setBusy(true);
    try {
      const updated = await api.voidInvoice(invoice.id, "cancelled by owner");
      setInvoice(updated);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not void the bill.");
    } finally {
      setBusy(false);
    }
  }

  if (error && !invoice) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }
  if (!invoice) return <div className="text-[13px] text-crm-muted">Loading bill…</div>;

  const isVoid = invoice.status === "void";
  const due = invoiceDue(invoice);
  const intra = invoice.cgst_paise > 0 || invoice.sgst_paise > 0;

  return (
    <div className="space-y-5">
      <div className="no-print flex flex-wrap items-center gap-2 text-[11px] text-crm-muted">
        <Link href="/invoices" className="inline-flex items-center gap-1 hover:text-crm-text">
          <ArrowLeft className="h-3.5 w-3.5" /> Bills
        </Link>
        <span>/</span>
        <span className="font-medium text-crm-text">{invoice.number}</span>
      </div>

      <div className="no-print flex flex-col gap-4 border-b border-crm-line pb-5 lg:flex-row lg:items-start lg:justify-between">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-[26px] font-semibold leading-tight tracking-[-0.02em] text-crm-text">{invoice.number}</h1>
            <StatusPill tone={STATUS_TONE[invoice.status] ?? "neutral"}>{invoice.status}</StatusPill>
            {isVoid ? <StatusPill tone="neutral">Void</StatusPill> : null}
          </div>
          <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-crm-muted">
            <Link href={`/customers/${invoice.customer_id}`} className="font-medium text-crm-text hover:underline">
              {invoice.customer_snapshot.name || (invoice.is_walkin ? "Cash Customer" : "Customer")}
            </Link>
            <span>·</span>
            <span>{new Date(invoice.issued_at).toLocaleDateString("en-IN", { day: "numeric", month: "long", year: "numeric" })}</span>
            <span>·</span>
            <span>{invoice.lines.length} line{invoice.lines.length === 1 ? "" : "s"}</span>
            {invoice.gst_enabled ? <><span>·</span><span>GST bill</span></> : null}
          </div>
        </div>
        <div className="no-print flex flex-wrap items-center gap-2">
          {!isVoid && due > 0 ? (
            <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">
              <Wallet className="h-3.5 w-3.5" /> Record payment
            </Link>
          ) : null}
          <button onClick={() => void downloadPdfFile()} disabled={busy} className="inline-flex h-8 items-center gap-1.5 rounded-md bg-crm-text px-3 text-[12px] font-medium text-white transition hover:bg-black disabled:opacity-60">
            <Download className="h-3.5 w-3.5" /> {busy ? "Building…" : "PDF"}
          </button>
          <button onClick={() => window.print()} className="inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">
            <Printer className="h-3.5 w-3.5" /> Print
          </button>
          {!isVoid && invoice.status === "unpaid" ? (
            <button onClick={() => void voidInvoice()} disabled={busy} className="inline-flex h-8 items-center gap-1.5 rounded-md border border-rose-200 bg-rose-50 px-3 text-[12px] font-medium text-rose-700 transition hover:border-rose-400 disabled:opacity-60">
              <Trash2 className="h-3.5 w-3.5" /> Void
            </button>
          ) : null}
        </div>
      </div>

      {error ? <div className="no-print rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-[12px] text-rose-700">{error}</div> : null}

      <div className="no-print grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard label="Bill total" value={inr(invoice.total_paise)} hint={`${invoice.lines.length} line${invoice.lines.length === 1 ? "" : "s"}`} icon={Receipt} />
        <KpiCard label="Paid" value={inr(invoice.paid_paise)} hint={`${payments.length} payment${payments.length === 1 ? "" : "s"}`} icon={Wallet} />
        <KpiCard label="Still due" value={inr(due)} hint={isVoid ? "Voided — nothing due" : due > 0 ? "Collect from customer" : "Settled"} />
        <KpiCard label="GST" value={inr(invoice.tax_paise)} hint={invoice.gst_enabled ? "CGST + SGST" : "No GST"} />
      </div>

      <div className="grid gap-3 xl:grid-cols-[1.55fr_1fr]">
        <div ref={sheetRef} className="crm-card mx-auto w-full bg-white p-6 print:max-w-none print:border-0 print:p-0 print:shadow-none">
          <div className="flex items-start justify-between gap-6 border-b border-ink pb-5">
            <div>
              <p className="text-2xl font-semibold">{business?.name ?? "—"}</p>
              {business?.address?.line1 ? <p className="mt-1 text-sm text-muted">{business.address.line1}</p> : null}
              {business?.address?.city ? <p className="text-sm text-muted">{business.address.city}{business.address.pincode ? ` ${business.address.pincode}` : ""}</p> : null}
              {business?.phone ? <p className="text-sm text-muted">{business.phone}</p> : null}
              {business?.gstin ? <p className="mt-1 text-sm"><span className="text-muted">GSTIN: </span>{business.gstin}</p> : null}
            </div>
            <div className="text-right">
              <p className="text-xs uppercase tracking-[0.18em] text-muted">Tax Invoice</p>
              <p className="mt-1 text-lg font-semibold">{invoice.number}</p>
              <p className="text-sm text-muted">{new Date(invoice.issued_at).toLocaleDateString("en-IN", { day: "2-digit", month: "short", year: "numeric" })}</p>
              {isVoid ? <p className="mt-1 text-sm font-semibold text-vermillion">VOID</p> : null}
            </div>
          </div>

          <div className="mt-5 grid grid-cols-2 gap-6 text-sm">
            <div>
              <p className="text-xs uppercase tracking-wider text-muted">Bill to</p>
              <p className="mt-1 font-medium">{invoice.customer_snapshot.name}</p>
              {invoice.customer_snapshot.phone ? <p className="tabular text-muted">{invoice.customer_snapshot.phone}</p> : null}
              {invoice.customer_snapshot.gstin ? <p className="text-muted">GSTIN: {invoice.customer_snapshot.gstin}</p> : null}
            </div>
            <div className="text-right">
              <p className="text-xs uppercase tracking-wider text-muted">Place of supply</p>
              <p className="mt-1">{invoice.place_of_supply || "—"}</p>
            </div>
          </div>

          <table className="mt-6 w-full border-collapse text-sm">
            <thead>
              <tr className="border-b border-ink text-left">
                <th className="py-2 pr-2 font-medium">#</th>
                <th className="py-2 pr-2 font-medium">Item</th>
                <th className="py-2 pr-2 text-right font-medium">Qty</th>
                <th className="py-2 pr-2 text-right font-medium">Rate</th>
                <th className="py-2 pr-2 text-right font-medium">Taxable</th>
                {intra ? <th className="py-2 pr-2 text-right font-medium">CGST</th> : null}
                {intra ? <th className="py-2 pr-2 text-right font-medium">SGST</th> : null}
                {!intra && invoice.gst_enabled ? <th className="py-2 pr-2 text-right font-medium">IGST</th> : null}
                <th className="py-2 text-right font-medium">Total</th>
              </tr>
            </thead>
            <tbody>
              {invoice.lines.map((line, i) => (
                <tr key={`${line.name}-${i}`} className="border-b border-line/70 align-top">
                  <td className="py-2 pr-2 text-muted">{i + 1}</td>
                  <td className="py-2 pr-2">{line.name}</td>
                  <td className="tabular py-2 pr-2 text-right">{fmtQty(line.qty)} {line.unit}</td>
                  <td className="tabular py-2 pr-2 text-right">{inr(line.rate_paise)}</td>
                  <td className="tabular py-2 pr-2 text-right">{inr(line.taxable_paise)}</td>
                  {intra ? <td className="tabular py-2 pr-2 text-right">{inr(line.cgst_paise)}</td> : null}
                  {intra ? <td className="tabular py-2 pr-2 text-right">{inr(line.sgst_paise)}</td> : null}
                  {!intra && invoice.gst_enabled ? <td className="tabular py-2 pr-2 text-right">{inr(line.igst_paise)}</td> : null}
                  <td className="tabular py-2 text-right font-medium">{inr(line.line_total_paise)}</td>
                </tr>
              ))}
            </tbody>
          </table>

          <div className="mt-5 flex justify-end">
            <dl className="w-72 space-y-1.5 text-sm">
              <div className="flex justify-between"><dt className="text-muted">Subtotal</dt><dd className="tabular">{inr(invoice.subtotal_paise)}</dd></div>
              {invoice.cgst_paise > 0 ? <div className="flex justify-between"><dt className="text-muted">CGST</dt><dd className="tabular">{inr(invoice.cgst_paise)}</dd></div> : null}
              {invoice.sgst_paise > 0 ? <div className="flex justify-between"><dt className="text-muted">SGST</dt><dd className="tabular">{inr(invoice.sgst_paise)}</dd></div> : null}
              {invoice.igst_paise > 0 ? <div className="flex justify-between"><dt className="text-muted">IGST</dt><dd className="tabular">{inr(invoice.igst_paise)}</dd></div> : null}
              {invoice.round_off_paise !== 0 ? <div className="flex justify-between"><dt className="text-muted">Round off</dt><dd className="tabular">{inr(invoice.round_off_paise)}</dd></div> : null}
              <div className="flex justify-between border-t border-ink pt-2 text-base font-semibold"><dt>Total</dt><dd className="tabular">{inr(invoice.total_paise)}</dd></div>
            </dl>
          </div>

          <p className="mt-4 text-sm"><span className="text-muted">In words: </span>{invoice.amount_in_words}</p>

          <div className="mt-10 flex items-end justify-between gap-6 border-t border-line pt-5">
            <div className="flex items-center gap-4">
              {qr ? <img src={qr} alt="UPI payment QR code" className="h-28 w-28" /> : null}
              <div>
                <p className="text-xs uppercase tracking-wider text-muted">Scan to pay · UPI</p>
                <p className="mt-1 text-sm">{business?.upi_id ?? "UPI ID not set"}</p>
              </div>
            </div>
            <p className="text-xs text-muted">Computer-generated invoice</p>
          </div>
        </div>

        <div className="no-print space-y-3">
          <SectionCard title="Record" description="Status and payment history">
            <div className="flex items-center justify-between">
              <span className="text-[12px] text-crm-muted">Status</span>
              <StatusPill tone={STATUS_TONE[invoice.status] ?? "neutral"}>{invoice.status}</StatusPill>
            </div>
            <div className="mt-3 flex items-center justify-between">
              <span className="text-[12px] text-crm-muted">Customer</span>
              <Link href={`/customers/${invoice.customer_id}`} className="text-[12px] font-medium text-crm-text hover:underline">
                {invoice.customer_snapshot.name || "Cash Customer"}
              </Link>
            </div>
            <div className="mt-3 flex items-center justify-between">
              <span className="text-[12px] text-crm-muted">Total</span>
              <span className="tabular text-[12px] font-semibold text-crm-text">{inr(invoice.total_paise)}</span>
            </div>
            <div className="mt-3 flex items-center justify-between">
              <span className="text-[12px] text-crm-muted">Paid</span>
              <span className="tabular text-[12px] font-medium text-emerald-700">{inr(invoice.paid_paise)}</span>
            </div>
            <div className="mt-3 flex items-center justify-between border-t border-crm-line pt-3">
              <span className="text-[12px] font-medium text-crm-text">Due</span>
              <span className="tabular text-[14px] font-semibold text-crm-text">{inr(due)}</span>
            </div>
            {!isVoid && due > 0 ? (
              <Link href="/voice" className="mt-4 flex h-8 items-center justify-center gap-1.5 rounded-md bg-vermillion text-[12px] font-medium text-white transition hover:bg-vermillion-dark">
                <Mic className="h-3.5 w-3.5" /> Record payment by voice
              </Link>
            ) : null}
          </SectionCard>

          <SectionCard title="Payments" description={`${payments.length} against this bill`} bodyClassName="p-0">
            {payments.length === 0 ? (
              <EmptyState icon={Wallet} title="No payments yet" description="Record one when the customer pays." />
            ) : (
              <ul className="divide-y divide-crm-line">
                {payments.map((payment) => {
                  const allocation = payment.allocations.find((item) => item.invoice_id === invoice.id);
                  return (
                    <li key={payment.id} className="flex items-center justify-between gap-3 px-4 py-2.5">
                      <div>
                        <p className="text-[12px] font-medium capitalize text-crm-text">{payment.mode}</p>
                        <p className="text-[10px] text-crm-muted">{new Date(payment.received_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" })}</p>
                      </div>
                      <span className="tabular text-[12px] font-semibold text-crm-text">{inr(allocation?.amount_paise ?? payment.amount_paise)}</span>
                    </li>
                  );
                })}
              </ul>
            )}
          </SectionCard>

          <SectionCard title="Timeline" description="Bill history">
            <ul className="space-y-3">
              <li className="flex gap-2">
                <span className="mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-vermillion" />
                <div>
                  <p className="text-[12px] font-medium text-crm-text">Bill issued</p>
                  <p className="text-[10px] text-crm-muted">{new Date(invoice.issued_at).toLocaleString("en-IN", { day: "numeric", month: "short", year: "numeric", hour: "numeric", minute: "2-digit" })}</p>
                </div>
              </li>
              {payments.map((payment) => (
                <li key={`timeline-${payment.id}`} className="flex gap-2">
                  <span className="mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500" />
                  <div>
                    <p className="text-[12px] font-medium text-crm-text">Payment received · {inr(payment.amount_paise)}</p>
                    <p className="text-[10px] text-crm-muted">{payment.mode} · {new Date(payment.received_at).toLocaleString("en-IN", { day: "numeric", month: "short", hour: "numeric", minute: "2-digit" })}</p>
                  </div>
                </li>
              ))}
              {isVoid ? (
                <li className="flex gap-2">
                  <span className="mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-crm-muted" />
                  <div>
                    <p className="text-[12px] font-medium text-crm-text">Bill voided</p>
                    <p className="text-[10px] text-crm-muted">{invoice.void_reason || "No reason recorded"}</p>
                  </div>
                </li>
              ) : null}
            </ul>
          </SectionCard>
        </div>
      </div>
    </div>
  );
}
