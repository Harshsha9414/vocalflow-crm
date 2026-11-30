"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Activity, NotebookPen, Package, Receipt, Users, Wallet } from "lucide-react";
import { api, destination, getMe, type ActivityEvent, type Me } from "@/lib/api";
import { inr } from "@/lib/format";
import { EmptyState, PageHeader, SectionCard } from "@/components/crm/ui";

type Filter = "all" | "bills" | "payments" | "customers" | "stock" | "notes";

const TYPE_ICON = {
  bills: Receipt,
  payments: Wallet,
  customers: Users,
  stock: Package,
  notes: NotebookPen,
};

export default function ActivityPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [events, setEvents] = useState<ActivityEvent[]>([]);
  const [filter, setFilter] = useState<Filter>("all");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    Promise.all([getMe(), api.activity("all", 250)])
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
        setEvents(res.events ?? []);
      })
      .catch(() => setError("Could not load activity."))
      .finally(() => setLoading(false));
  }, [router]);

  const counts = useMemo(() => {
    const map = new Map<string, number>();
    for (const event of events) map.set(event.type, (map.get(event.type) ?? 0) + 1);
    return map;
  }, [events]);

  const filtered = filter === "all" ? events : events.filter((event) => event.type === filter);
  const grouped = useMemo(() => {
    const map = new Map<string, ActivityEvent[]>();
    for (const event of filtered) {
      const key = new Date(event.date).toLocaleDateString("en-IN", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
      const list = map.get(key) ?? [];
      list.push(event);
      map.set(key, list);
    }
    return Array.from(map.entries());
  }, [filtered]);

  if (error) {
    return <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-[13px] text-rose-700">{error}</div>;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        eyebrow="Activity"
        title="Everything that happened"
        description="Bills, payments, new customers, stock changes and notes, in one timeline."
        actions={
          <div className="flex flex-wrap items-center gap-1 rounded-md border border-crm-line bg-white p-0.5">
            {(["all", "bills", "payments", "customers", "stock", "notes"] as Filter[]).map((entry) => (
              <button
                key={entry}
                onClick={() => setFilter(entry)}
                className={`h-7 rounded px-2.5 text-[11px] font-medium capitalize transition ${
                  filter === entry ? "bg-crm-active text-crm-text" : "text-crm-muted hover:text-crm-text"
                }`}
              >
                {entry[0].toUpperCase() + entry.slice(1)}
              </button>
            ))}
          </div>
        }
      />

      <div className="grid gap-3 sm:grid-cols-3 lg:grid-cols-5">
        {[
          { label: "Bills", value: counts.get("bills") ?? 0, type: "bills" as const, icon: Receipt },
          { label: "Payments", value: counts.get("payments") ?? 0, type: "payments" as const, icon: Wallet },
          { label: "Customers", value: counts.get("customers") ?? 0, type: "customers" as const, icon: Users },
          { label: "Stock", value: counts.get("stock") ?? 0, type: "stock" as const, icon: Package },
          { label: "Notes", value: counts.get("notes") ?? 0, type: "notes" as const, icon: NotebookPen },
        ].map((entry) => {
          const Icon = entry.icon;
          return (
            <button key={entry.label} onClick={() => setFilter(entry.type)} className="crm-card flex items-center gap-3 p-4 text-left transition hover:border-vermillion/30">
              <span className="flex h-8 w-8 items-center justify-center rounded-md bg-crm-hover text-crm-muted">
                <Icon className="h-4 w-4" />
              </span>
              <div>
                <p className="text-[11px] text-crm-muted">{entry.label}</p>
                <p className="text-[18px] font-semibold text-crm-text">{entry.value}</p>
              </div>
            </button>
          );
        })}
      </div>

      <SectionCard title={filter === "all" ? "Full timeline" : `${filter} timeline`} description={`${filtered.length} events`} bodyClassName="p-0">
        {loading ? (
          <div className="px-4 py-10 text-center text-[12px] text-crm-muted">Loading activity…</div>
        ) : filtered.length === 0 ? (
          <EmptyState icon={Activity} title="No activity yet" description="Start by adding a customer or creating a bill." action={{ href: "/voice", label: "Speak to Vocalflow" }} />
        ) : (
          <div>
            {grouped.map(([day, dayEvents]) => (
              <div key={day}>
                <div className="sticky top-[52px] z-10 border-y border-crm-line bg-crm-hover/80 px-4 py-1.5 text-[10px] font-semibold uppercase tracking-[0.1em] text-crm-muted backdrop-blur">
                  {day}
                </div>
                <ul className="divide-y divide-crm-line">
                  {dayEvents.map((event) => {
                    const Icon = TYPE_ICON[event.type as keyof typeof TYPE_ICON] ?? Activity;
                    return (
                      <li key={event.id}>
                        <Link href={event.href} className="crm-row flex items-center gap-3 px-4 py-3 transition">
                          <span className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-full border ${
                            event.tone === "good" ? "border-emerald-200 bg-emerald-50 text-emerald-700" : event.tone === "warn" ? "border-amber-200 bg-amber-50 text-amber-800" : event.tone === "accent" ? "border-vermillion/20 bg-vermillion/5 text-vermillion" : "border-crm-line bg-crm-hover text-crm-muted"
                          }`}>
                            <Icon className="h-3.5 w-3.5" />
                          </span>
                          <div className="min-w-0 flex-1">
                            <p className="truncate text-[12px] font-medium text-crm-text">{event.title}</p>
                            <p className="truncate text-[10px] text-crm-muted">{event.detail}</p>
                          </div>
                          <div className="text-right">
                            {event.amount_paise ? <p className="tabular text-[11px] font-semibold text-crm-text">{inr(event.amount_paise)}</p> : null}
                            <p className="text-[10px] text-crm-muted">{new Date(event.date).toLocaleTimeString("en-IN", { hour: "numeric", minute: "2-digit" })}</p>
                          </div>
                        </Link>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </div>
        )}
      </SectionCard>
    </div>
  );
}
