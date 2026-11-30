"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import {
  ArrowLeft,
  CalendarDays,
  IndianRupee,
  Mic,
  NotebookPen,
  Phone,
  Plus,
  Receipt,
  Trash2,
  Wallet,
} from "lucide-react";
import { api, ApiError, getMe, type Invoice, type Me, type Note, type Statement } from "@/lib/api";
import { inr, invoiceDue } from "@/lib/format";
import { EmptyState, KpiCard, SectionCard, StatusPill } from "@/components/crm/ui";
import { useVoicePageContext } from "@/lib/voice-context";

const REASON: Record<string, string> = {
  opening: "Opening balance",
  invoice: "Bill",
  payment: "Payment received",
  advance: "Advance received",
  advance_applied: "Advance applied",
  void_reversal: "Bill voided",
  adjustment: "Adjustment",
};

type Tab = "overview" | "bills" | "ledger" | "notes";

const TABS: { id: Tab; label: string }[] = [
  { id: "overview", label: "Overview" },
  { id: "bills", label: "Bills" },
  { id: "ledger", label: "Ledger" },
  { id: "notes", label: "Notes" },
];

export default function CustomerRecordPage() {
  const router = useRouter();
  const params = useParams<{ id: string }>();
  const id = Array.isArray(params.id) ? params.id[0] : params.id;

  const [me, setMe] = useState<Me | null>(null);
  const [data, setData] = useState<Statement | null>(null);
  const [invoices, setInvoices] = useState<Invoice[]>([]);
  const [notes, setNotes] = useState<Note[]>([]);
  const [tab, setTab] = useState<Tab>("overview");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const noteRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    if (!id) return;
    Promise.all([getMe(), api.getStatement(id), api.listInvoices(), api.listNotes(id)])
      .then(([m, statement, allInvoices, noteList]) => {
        if (!m) {
          router.replace("/login");
          return;
        }
        setMe(m);
        setData(statement);
        setInvoices((allInvoices.invoices ?? []).filter((invoice) => invoice.customer_id === id));
        setNotes(noteList.notes ?? []);
      })
      .catch((err) => {
        if (err instanceof ApiError && err.status === 401) router.replace("/login");
        else if (err instanceof ApiError && err.status === 404) setError("Customer not found.");
        else setError("Could not load this customer.");
      });
  }, [id, router]);

  const stats = useMemo(() => {
    if (!data) return { lifetime: 0, average: 0, openDue: 0, last: undefined as string | undefined, invoiceCount: 0 };
    const invoiceEntries = data.entries.filter((entry) => entry.reason === "invoice" && entry.entry_type === "debit");
    const lifetime = invoiceEntries.reduce((sum, entry) => sum + entry.amount_paise, 0);
    const last = invoiceEntries.at(-1)?.created_at;
    return {
      lifetime,
      average: invoiceEntries.length ? Math.round(lifetime / invoiceEntries.length) : 0,
      openDue: data.invoices.reduce((sum, invoice) => sum + invoiceDue(invoice), 0),
      last,
      invoiceCount: invoiceEntries.length,
    };
  }, [data]);

  useVoicePageContext({
    page: "customer",
    customerId: id,
    customerName: data?.customer.name,
  });

  const timeline = useMemo(() => {
    if (!data) return [];
    const entries = data.entries.slice(-12).map((entry) => ({
      id: `entry-${entry.id}`,
      title: REASON[entry.reason] ?? entry.reason,
      detail: entry.entry_type === "debit" ? "Debit" : "Credit",
      amount: entry.amount_paise,
      debit: entry.entry_type === "debit",
      date: entry.created_at,
      href: entry.reference_id && entry.reference_kind === "invoice" ? `/invoices/${entry.reference_id}` : undefined,
    }));
    const noteRows = notes.slice(0, 5).map((item) => ({
      id: `note-${item.id}`,
      title: "Note",
      detail: item.body,
      amount: 0,
      debit: false,
      date: item.created_at,
      href: undefined,
    }));
    return [...entries, ...noteRows].sort((a, b) => new Date(b.date).getTime() - new Date(a.date).getTime()).slice(0, 10);
  }, [data, notes]);

  async function addNote() {
    if (!id || !note.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const created = await api.createNote(id, note.trim());
      setNotes((current) => [created, ...current]);
      setNote("");
      setTab("notes");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save the note.");
    } finally {
      setBusy(false);
    }
  }

  async function deleteCustomer() {
    if (!id) return;
    if (!window.confirm(`Delete ${customer?.name ?? "this customer"} permanently? Bills and history are never deleted — this only works for customers with no bills.`)) return;
    setBusy(true);
    setError(null);
    try {
      await api.deleteCustomer(id);
      router.replace("/customers");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not delete the customer.");
      setBusy(false);
    }
  }

  async function deleteNote(noteId: string) {
    if (!id) return;
    if (!window.confirm("Delete this note?")) return;
    try {
      await api.deleteNote(id, noteId);
      setNotes((current) => current.filter((item) => item.id !== noteId));
    } catch {
      setError("Could not delete the note.");
    }
  }

  function focusNote() {
    setTab("notes");
    window.setTimeout(() => noteRef.current?.focus(), 80);
  }

  if (error && !data) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  if (!data) {
    return <div className="text-[13px] text-crm-muted">Loading customer…</div>;
  }

  const customer = data.customer;
  const balance = data.balance_paise;
  const isAdvance = balance < 0;
  const initials = customer.name.split(" ").slice(0, 2).map((part) => part[0]?.toUpperCase()).join("");

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2 text-[11px] text-crm-muted">
        <Link href="/customers" className="inline-flex items-center gap-1 hover:text-crm-text">
          <ArrowLeft className="h-3.5 w-3.5" /> Customers
        </Link>
        <span>/</span>
        <span className="font-medium text-crm-text">{customer.name}</span>
      </div>

      <div className="flex flex-col gap-4 border-b border-crm-line pb-5 lg:flex-row lg:items-start lg:justify-between">
        <div className="flex min-w-0 items-start gap-4">
          <span className="flex h-14 w-14 shrink-0 items-center justify-center rounded-full bg-crm-active text-[16px] font-semibold text-crm-text">
            {initials || "C"}
          </span>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="truncate text-[26px] font-semibold leading-tight tracking-[-0.02em] text-crm-text">{customer.name}</h1>
              <StatusPill tone={isAdvance ? "good" : balance > 0 ? "danger" : "neutral"}>
                {isAdvance ? "Advance" : balance > 0 ? "Has dues" : "Settled"}
              </StatusPill>
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] text-crm-muted">
              {customer.phone ? (
                <a href={`tel:${customer.phone}`} className="inline-flex items-center gap-1 hover:text-crm-text">
                  <Phone className="h-3.5 w-3.5" /> {customer.phone}
                </a>
              ) : (
                <span>No phone</span>
              )}
              <span className="inline-flex items-center gap-1">
                <CalendarDays className="h-3.5 w-3.5" /> Added {new Date(customer.created_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" })}
              </span>
              <span className="capitalize">Source: {customer.created_via === "voice" ? "Voice" : customer.created_via}</span>
            </div>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <a href={customer.phone ? `tel:${customer.phone}` : "#"} className={`inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium transition hover:bg-crm-hover ${customer.phone ? "text-crm-text" : "pointer-events-none text-crm-muted opacity-50"}`}>
            <Phone className="h-3.5 w-3.5" /> Call
          </a>
          <button onClick={focusNote} className="inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">
            <NotebookPen className="h-3.5 w-3.5" /> Add note
          </button>
          <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">
            <Wallet className="h-3.5 w-3.5" /> Payment
          </Link>
          <Link href="/voice" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-vermillion px-3 text-[12px] font-medium text-white transition hover:bg-vermillion-dark">
            <Plus className="h-3.5 w-3.5" /> New bill
          </Link>
          <button onClick={() => void deleteCustomer()} disabled={busy} className="inline-flex h-8 items-center gap-1.5 rounded-md border border-rose-300 bg-white px-3 text-[12px] font-medium text-rose-700 transition hover:bg-rose-50 disabled:opacity-50">
            <Trash2 className="h-3.5 w-3.5" /> Delete
          </button>
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard label={isAdvance ? "Advance" : "Balance due"} value={inr(Math.abs(balance))} hint={isAdvance ? "Credit with the shop" : "Current udhaar"} icon={Wallet} />
        <KpiCard label="Lifetime sales" value={inr(stats.lifetime)} hint={`${stats.invoiceCount} bills`} icon={IndianRupee} />
        <KpiCard label="Open bills" value={String(data.invoices.length)} hint={`${inr(stats.openDue)} due`} icon={Receipt} />
        <KpiCard label="Average bill" value={stats.average ? inr(stats.average) : "—"} hint={stats.last ? `Last ${new Date(stats.last).toLocaleDateString("en-IN", { day: "numeric", month: "short" })}` : "No purchases yet"} icon={CalendarDays} />
      </div>

      <div className="flex items-center gap-1 overflow-x-auto border-b border-crm-line">
        {TABS.map((entry) => (
          <button
            key={entry.id}
            onClick={() => setTab(entry.id)}
            className={`relative whitespace-nowrap px-3 pb-2 pt-1 text-[12px] font-medium transition ${
              tab === entry.id ? "text-crm-text" : "text-crm-muted hover:text-crm-text"
            }`}
          >
            {entry.label}
            {entry.id === "notes" && notes.length ? <span className="ml-1.5 rounded-full bg-crm-hover px-1.5 py-0.5 text-[9px]">{notes.length}</span> : null}
            {tab === entry.id ? <span className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-vermillion" /> : null}
          </button>
        ))}
      </div>

      {error ? <div className="rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-[12px] text-rose-700">{error}</div> : null}

      {tab === "overview" ? (
        <div className="grid gap-3 xl:grid-cols-[1.4fr_1fr]">
          <SectionCard title="Recent activity" description="Bills, payments and notes" bodyClassName="p-0">
            {timeline.length === 0 ? (
              <EmptyState icon={Receipt} title="No activity yet" description="Make a bill or record a payment." action={{ href: "/voice", label: "Start with voice" }} />
            ) : (
              <ul className="divide-y divide-crm-line">
                {timeline.map((event) => (
                  <li key={event.id}>
                    <Link href={event.href ?? "#"} className={`flex items-start gap-3 px-4 py-3 ${event.href ? "crm-row" : ""}`}>
                      <span className={`mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full ${event.debit ? "bg-vermillion" : event.amount ? "bg-emerald-500" : "bg-crm-line"}`} />
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-[12px] font-medium text-crm-text">{event.title}</p>
                        <p className="truncate text-[10px] text-crm-muted">{event.detail}</p>
                      </div>
                      <div className="text-right">
                        {event.amount ? <p className={`tabular text-[11px] font-medium ${event.debit ? "text-crm-text" : "text-emerald-700"}`}>{inr(event.amount)}</p> : null}
                        <p className="text-[10px] text-crm-muted">{new Date(event.date).toLocaleDateString("en-IN", { day: "numeric", month: "short" })}</p>
                      </div>
                    </Link>
                  </li>
                ))}
              </ul>
            )}
          </SectionCard>

          <div className="space-y-3">
            <SectionCard title="Open bills" description={`${data.invoices.length} unpaid`} bodyClassName="p-0" action={<button onClick={() => setTab("bills")} className="text-[11px] font-medium text-vermillion hover:underline">All bills →</button>}>
              {data.invoices.length === 0 ? (
                <EmptyState icon={Receipt} title="No open bills" description="Everything is paid." />
              ) : (
                <ul className="divide-y divide-crm-line">
                  {data.invoices.slice(0, 5).map((invoice) => (
                    <li key={invoice.id}>
                      <Link href={`/invoices/${invoice.id}`} className="crm-row flex items-center justify-between px-4 py-2.5">
                        <span className="text-[12px] font-medium text-crm-text">{invoice.number}</span>
                        <span className="tabular text-[12px] font-semibold text-crm-text">{inr(invoiceDue(invoice))}</span>
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </SectionCard>

            <SectionCard title="Contact" description="Saved details">
              <dl className="space-y-2 text-[12px]">
                <div className="flex justify-between gap-3"><dt className="text-crm-muted">Phone</dt><dd className="text-crm-text">{customer.phone || "—"}</dd></div>
                <div className="flex justify-between gap-3"><dt className="text-crm-muted">Added by</dt><dd className="capitalize text-crm-text">{customer.created_via}</dd></div>
                <div className="flex justify-between gap-3"><dt className="text-crm-muted">Average bill</dt><dd className="text-crm-text">{stats.average ? inr(stats.average) : "—"}</dd></div>
                <div className="flex justify-between gap-3"><dt className="text-crm-muted">Last purchase</dt><dd className="text-crm-text">{stats.last ? new Date(stats.last).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" }) : "—"}</dd></div>
              </dl>
            </SectionCard>
          </div>
        </div>
      ) : null}

      {tab === "bills" ? (
        <SectionCard title="All bills" description={`${invoices.length} bills`} bodyClassName="p-0">
          {invoices.length === 0 ? (
            <EmptyState icon={Receipt} title="No bills yet" description="Make the first bill for this customer." action={{ href: "/voice", label: "Make a bill" }} />
          ) : (
            <div className="overflow-x-auto">
              <table className="crm-table w-full min-w-[700px]">
                <thead className="border-b border-crm-line bg-crm-hover/50">
                  <tr>
                    <th className="px-4 py-2 text-left">Bill</th>
                    <th className="px-4 py-2 text-left">Date</th>
                    <th className="px-4 py-2 text-right">Total</th>
                    <th className="px-4 py-2 text-right">Paid</th>
                    <th className="px-4 py-2 text-right">Due</th>
                    <th className="px-4 py-2 text-right">Status</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-crm-line">
                  {invoices.map((invoice) => (
                    <tr key={invoice.id} className="crm-row">
                      <td className="px-4 py-2.5"><Link href={`/invoices/${invoice.id}`} className="font-medium text-crm-text hover:underline">{invoice.number}</Link></td>
                      <td className="px-4 py-2.5 text-crm-muted">{new Date(invoice.issued_at).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" })}</td>
                      <td className="tabular px-4 py-2.5 text-right text-crm-text">{inr(invoice.total_paise)}</td>
                      <td className="tabular px-4 py-2.5 text-right text-crm-muted">{inr(invoice.paid_paise)}</td>
                      <td className="tabular px-4 py-2.5 text-right font-medium text-crm-text">{invoiceDue(invoice) > 0 ? inr(invoiceDue(invoice)) : "—"}</td>
                      <td className="px-4 py-2.5 text-right">
                        <StatusPill tone={invoice.status === "paid" ? "good" : invoice.status === "void" ? "neutral" : invoice.status === "partial" ? "warn" : "danger"}>
                          {invoice.status}
                        </StatusPill>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </SectionCard>
      ) : null}

      {tab === "ledger" ? (
        <SectionCard title="Ledger" description="Append-only running balance" bodyClassName="p-0">
          {data.entries.length === 0 ? (
            <EmptyState icon={Wallet} title="No entries" description="Opening balance, bills and payments appear here." />
          ) : (
            <div className="overflow-x-auto">
              <table className="crm-table w-full min-w-[720px]">
                <thead className="border-b border-crm-line bg-crm-hover/50">
                  <tr>
                    <th className="px-4 py-2 text-left">Date</th>
                    <th className="px-4 py-2 text-left">Description</th>
                    <th className="px-4 py-2 text-right">Debit</th>
                    <th className="px-4 py-2 text-right">Credit</th>
                    <th className="px-4 py-2 text-right">Balance</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-crm-line">
                  {data.entries.map((entry) => (
                    <tr key={entry.id} className="crm-row">
                      <td className="px-4 py-2.5 text-crm-muted">{new Date(entry.created_at).toLocaleDateString("en-IN", { day: "2-digit", month: "short", year: "numeric" })}</td>
                      <td className="px-4 py-2.5 text-crm-text">{REASON[entry.reason] ?? entry.reason}</td>
                      <td className="tabular px-4 py-2.5 text-right text-crm-text">{entry.entry_type === "debit" ? inr(entry.amount_paise) : ""}</td>
                      <td className="tabular px-4 py-2.5 text-right text-emerald-700">{entry.entry_type === "credit" ? inr(entry.amount_paise) : ""}</td>
                      <td className="tabular px-4 py-2.5 text-right font-medium text-crm-text">{inr(entry.running_balance_paise)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <p className="border-t border-crm-line px-4 py-3 text-[11px] text-crm-muted">
            The ledger is append-only. A correction creates a new entry; nothing is edited or deleted.
          </p>
        </SectionCard>
      ) : null}

      {tab === "notes" ? (
        <div className="grid gap-3 xl:grid-cols-[1fr_1.4fr]">
          <SectionCard title="Add a note" description="Plain text, saved with your name and time.">
            <textarea
              ref={noteRef}
              value={note}
              onChange={(event) => setNote(event.target.value)}
              placeholder="Prefers delivery on Monday morning…"
              rows={5}
              className="w-full resize-none rounded-md border border-crm-line bg-white p-3 text-[13px] outline-none focus:border-crm-text/30"
            />
            <div className="mt-3 flex items-center justify-between">
              <span className="text-[10px] text-crm-muted">{note.length}/2000</span>
              <button
                onClick={() => void addNote()}
                disabled={busy || !note.trim()}
                className="inline-flex h-8 items-center gap-1.5 rounded-md bg-crm-text px-3 text-[12px] font-medium text-white transition hover:bg-black disabled:opacity-50"
              >
                <NotebookPen className="h-3.5 w-3.5" />
                {busy ? "Saving…" : "Save note"}
              </button>
            </div>
          </SectionCard>

          <SectionCard title="Notes" description={`${notes.length} note${notes.length === 1 ? "" : "s"}`} bodyClassName="p-0">
            {notes.length === 0 ? (
              <EmptyState icon={NotebookPen} title="No notes yet" description="Add context for the next conversation." />
            ) : (
              <ul className="divide-y divide-crm-line">
                {notes.map((item) => (
                  <li key={item.id} className="group px-4 py-3">
                    <div className="flex items-start justify-between gap-3">
                      <p className="whitespace-pre-wrap text-[12px] leading-relaxed text-crm-text">{item.body}</p>
                      <button
                        onClick={() => void deleteNote(item.id)}
                        className="rounded p-1 text-crm-muted opacity-0 transition hover:bg-rose-50 hover:text-rose-600 group-hover:opacity-100"
                        aria-label="Delete note"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                    <p className="mt-1 text-[10px] text-crm-muted">
                      {new Date(item.created_at).toLocaleString("en-IN", { day: "numeric", month: "short", hour: "numeric", minute: "2-digit" })} · {item.created_via}
                    </p>
                  </li>
                ))}
              </ul>
            )}
          </SectionCard>
        </div>
      ) : null}
    </div>
  );
}
