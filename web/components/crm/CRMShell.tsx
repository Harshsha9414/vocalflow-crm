"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  Activity,
  BarChart3,
  Bell,
  Building2,
  ChevronLeft,
  ChevronRight,
  CircleHelp,
  Command,
  FileText,
  LayoutDashboard,
  LogOut,
  Menu,
  Mic,
  Package,
  Plus,
  Receipt,
  Search,
  Settings,
  Users,
  Wallet,
  X,
  type LucideIcon,
} from "lucide-react";
import { api, destination, getMe, type Me, type Meta } from "@/lib/api";
import { VoiceContextProvider } from "@/lib/voice-context";
import VoiceDock from "@/components/crm/VoiceDock";

type NavItem = {
  href: string;
  label: string;
  icon: LucideIcon;
  exact?: boolean;
};

const FAVORITES: NavItem[] = [
  { href: "/app", label: "Dashboard", icon: LayoutDashboard, exact: true },
  { href: "/customers", label: "Customers", icon: Users },
  { href: "/invoices", label: "Bills", icon: Receipt },
];

const WORKSPACE: NavItem[] = [
  { href: "/stock", label: "Inventory", icon: Package },
  { href: "/payments", label: "Payments", icon: Wallet },
  { href: "/analytics", label: "Analytics", icon: BarChart3 },
  { href: "/reports", label: "Reports", icon: FileText },
  { href: "/activity", label: "Activity", icon: Activity },
];

const BOTTOM: NavItem[] = [
  { href: "/voice", label: "Voice console", icon: Mic },
  { href: "/settings", label: "Settings", icon: Settings },
];

const MOBILE: NavItem[] = [
  { href: "/app", label: "Home", icon: LayoutDashboard, exact: true },
  { href: "/customers", label: "Customers", icon: Users },
  { href: "/invoices", label: "Bills", icon: Receipt },
  { href: "/stock", label: "Stock", icon: Package },
];

function isActive(pathname: string, item: NavItem): boolean {
  if (item.exact) return pathname === item.href;
  return pathname === item.href || pathname.startsWith(`${item.href}/`);
}

function breadcrumb(pathname: string): string {
  const labels: Record<string, string> = {
    app: "Dashboard",
    customers: "Customers",
    invoices: "Bills",
    stock: "Inventory",
    payments: "Payments",
    analytics: "Analytics",
    reports: "Reports",
    activity: "Activity",
    settings: "Settings",
    voice: "Voice console",
  };
  const parts = pathname.split("/").filter(Boolean);
  const base = labels[parts[0]] ?? "Workspace";
  if (parts.length > 1 && (parts[0] === "customers" || parts[0] === "invoices" || parts[0] === "stock")) {
    return `${base} / Record`;
  }
  return base;
}

export default function CRMShell({ children }: { children: React.ReactNode }) {
  const pathname = usePathname();
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [collapsed, setCollapsed] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const [palette, setPalette] = useState(false);
  const [leaving, setLeaving] = useState(false);

  useEffect(() => {
    try {
      setCollapsed(window.localStorage.getItem("vf_sidebar_collapsed") === "1");
    } catch {
      /* ignore */
    }
  }, []);

  useEffect(() => {
    Promise.all([getMe(), api.meta().catch(() => null)])
      .then(([m, info]) => {
        if (!m) {
          router.replace("/login");
          return;
        }
        if (m.onboarding.required) {
          router.replace(destination(m));
          return;
        }
        setMe(m);
        setMeta(info);
      })
      .catch(() => router.replace("/login"));
  }, [router]);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setPalette((open) => !open);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  useEffect(() => {
    setDrawer(false);
  }, [pathname]);

  const toggleCollapsed = useCallback(() => {
    setCollapsed((value) => {
      const next = !value;
      try {
        window.localStorage.setItem("vf_sidebar_collapsed", next ? "1" : "0");
      } catch {
        /* ignore */
      }
      return next;
    });
  }, []);

  async function logout() {
    setLeaving(true);
    try {
      await api.logout();
    } finally {
      router.replace("/");
    }
  }

  const initials = useMemo(() => {
    const name = me?.user?.name?.trim() || "V";
    return name
      .split(/\s+/)
      .slice(0, 2)
      .map((part) => part[0]?.toUpperCase())
      .join("");
  }, [me?.user?.name]);

  if (!me) {
    return (
      <div className="crm-root flex min-h-dvh items-center justify-center">
        <div className="flex items-center gap-3 text-[13px] text-crm-muted">
          <span className="h-4 w-4 animate-spin rounded-full border-2 border-crm-line border-t-vermillion" />
          Loading workspace…
        </div>
      </div>
    );
  }

  const businessName = me.business?.name || "Your business";
  const voiceLabel = meta?.modes?.stt?.available
    ? meta.modes.stt.name.charAt(0).toUpperCase() + meta.modes.stt.name.slice(1)
    : "Voice off";

  return (
    <VoiceContextProvider>
    <div className="crm-root min-h-dvh">
      <div
        className={`fixed inset-0 z-40 bg-black/25 transition-opacity lg:hidden ${drawer ? "opacity-100" : "pointer-events-none opacity-0"}`}
        onClick={() => setDrawer(false)}
        aria-hidden
      />
      <aside
        className={`fixed inset-y-0 left-0 z-50 flex flex-col border-r border-crm-line bg-crm-sidebar transition-transform duration-200 print:hidden lg:translate-x-0 ${
          drawer ? "translate-x-0" : "-translate-x-full"
        } ${collapsed ? "w-[64px]" : "w-[248px]"}`}
      >
        <SidebarHeader collapsed={collapsed} businessName={businessName} onClose={() => setDrawer(false)} />
        <nav className="crm-scroll flex-1 overflow-y-auto px-2 py-3">
          <NavGroup label="Favorites" items={FAVORITES} pathname={pathname} collapsed={collapsed} onNavigate={() => setDrawer(false)} />
          <NavGroup label="Workspace" items={WORKSPACE} pathname={pathname} collapsed={collapsed} onNavigate={() => setDrawer(false)} />
        </nav>
        <div className="border-t border-crm-line px-2 py-2">
          <NavGroup items={BOTTOM} pathname={pathname} collapsed={collapsed} onNavigate={() => setDrawer(false)} />
          <div className={`mt-2 flex items-center gap-2 rounded-md px-2 py-2 ${collapsed ? "justify-center" : ""}`}>
            <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-crm-text text-[10px] font-semibold text-white">
              {initials}
            </span>
            {!collapsed ? (
              <div className="min-w-0 flex-1">
                <p className="truncate text-[12px] font-medium text-crm-text">{me.user.name}</p>
                <p className="truncate text-[10px] text-crm-muted">{me.user.email}</p>
              </div>
            ) : null}
            {!collapsed ? (
              <button
                onClick={() => void logout()}
                disabled={leaving}
                aria-label="Sign out"
                className="rounded p-1.5 text-crm-muted transition hover:bg-crm-hover hover:text-crm-text disabled:opacity-50"
              >
                <LogOut className="h-3.5 w-3.5" />
              </button>
            ) : null}
          </div>
          {!collapsed ? (
            <div className="flex items-center gap-1.5 px-2 pb-1 pt-1 text-[10px] text-crm-muted">
              <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
              {voiceLabel} · {meta?.modes?.stt?.languages?.includes("hi") ? "EN / HI" : "English"}
            </div>
          ) : null}
        </div>
        <button
          onClick={toggleCollapsed}
          className="absolute -right-3 top-[72px] hidden h-6 w-6 items-center justify-center rounded-full border border-crm-line bg-white text-crm-muted shadow-sm transition hover:text-crm-text lg:flex"
          aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
        >
          {collapsed ? <ChevronRight className="h-3.5 w-3.5" /> : <ChevronLeft className="h-3.5 w-3.5" />}
        </button>
      </aside>

      <div className={`min-h-dvh transition-[padding] duration-200 print:pl-0 ${collapsed ? "lg:pl-[64px]" : "lg:pl-[248px]"}`}>
        <header className="sticky top-0 z-30 flex h-[52px] print:hidden items-center gap-2 border-b border-crm-line bg-white/90 px-3 backdrop-blur md:px-5">
          <button
            onClick={() => setDrawer(true)}
            className="flex h-8 w-8 items-center justify-center rounded-md text-crm-muted transition hover:bg-crm-hover hover:text-crm-text lg:hidden"
            aria-label="Open menu"
          >
            <Menu className="h-4 w-4" />
          </button>
          <div className="hidden min-w-0 items-center gap-1.5 text-[12px] text-crm-muted sm:flex">
            <Building2 className="h-3.5 w-3.5" />
            <span className="truncate">{businessName}</span>
            <span className="text-crm-line">/</span>
            <span className="font-medium text-crm-text">{breadcrumb(pathname)}</span>
          </div>
          <div className="ml-auto flex items-center gap-1.5">
            <button
              onClick={() => setPalette(true)}
              className="flex h-8 items-center gap-2 rounded-md border border-crm-line bg-white px-2.5 text-[12px] text-crm-muted transition hover:border-crm-text/20 hover:text-crm-text"
              aria-label="Search or run a command"
            >
              <Search className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">Search</span>
              <kbd className="hidden rounded border border-crm-line bg-crm-hover px-1 py-0.5 text-[10px] md:inline">⌘K</kbd>
            </button>
            <button
              onClick={() => setPalette(true)}
              className="flex h-8 items-center gap-1.5 rounded-md bg-crm-text px-2.5 text-[12px] font-medium text-white transition hover:bg-black"
            >
              <Plus className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">New</span>
            </button>
            <button
              onClick={() => router.push("/activity")}
              className="relative flex h-8 w-8 items-center justify-center rounded-md text-crm-muted transition hover:bg-crm-hover hover:text-crm-text"
              aria-label="Notifications"
              title="Open activity"
            >
              <Bell className="h-4 w-4" />
              <span className="absolute right-2 top-2 h-1.5 w-1.5 rounded-full bg-vermillion" />
            </button>
            <Link
              href="/settings"
              className="ml-0.5 flex h-7 w-7 items-center justify-center rounded-full bg-crm-text text-[10px] font-semibold text-white"
              aria-label="Profile and settings"
              title="Profile and settings"
            >
              {initials}
            </Link>
          </div>
        </header>

        <main className="mx-auto w-full max-w-[1440px] px-3 pb-24 pt-5 sm:px-5 md:px-7 md:pb-10 md:pt-6 print:max-w-none print:p-0">
          {children}
        </main>
      </div>

      <nav className="fixed inset-x-0 bottom-0 z-40 grid grid-cols-5 border-t border-crm-line bg-white/95 pb-[env(safe-area-inset-bottom)] backdrop-blur print:hidden lg:hidden">
        {MOBILE.map((item) => {
          const Icon = item.icon;
          const active = isActive(pathname, item);
          return (
            <Link
              key={item.href}
              href={item.href}
              className={`flex flex-col items-center gap-0.5 py-2 text-[10px] transition ${
                active ? "text-vermillion" : "text-crm-muted"
              }`}
            >
              <Icon className="h-4 w-4" strokeWidth={active ? 2.2 : 1.8} />
              {item.label}
            </Link>
          );
        })}
        <button
          onClick={() => setDrawer(true)}
          className="flex flex-col items-center gap-0.5 py-2 text-[10px] text-crm-muted"
        >
          <Menu className="h-4 w-4" strokeWidth={1.8} />
          More
        </button>
      </nav>

      <VoiceDock language={me?.business?.voice_language || "hinglish"} />
      <CommandPalette open={palette} onClose={() => setPalette(false)} />
    </div>
    </VoiceContextProvider>
  );
}

function SidebarHeader({
  collapsed,
  businessName,
  onClose,
}: {
  collapsed: boolean;
  businessName: string;
  onClose: () => void;
}) {
  return (
    <div className={`flex h-[52px] items-center border-b border-crm-line px-3 ${collapsed ? "justify-center" : "justify-between"}`}>
      <Link href="/app" className="flex min-w-0 items-center gap-2">
        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-vermillion text-[12px] font-bold text-white">
          V
        </span>
        {!collapsed ? (
          <span className="min-w-0">
            <span className="block truncate text-[13px] font-semibold tracking-tight text-crm-text">Vocalflow</span>
            <span className="block truncate text-[10px] text-crm-muted">{businessName}</span>
          </span>
        ) : null}
      </Link>
      {!collapsed ? (
        <button onClick={onClose} className="rounded p-1 text-crm-muted hover:bg-crm-hover lg:hidden" aria-label="Close menu">
          <X className="h-4 w-4" />
        </button>
      ) : null}
    </div>
  );
}

function NavGroup({
  label,
  items,
  pathname,
  collapsed,
  onNavigate,
}: {
  label?: string;
  items: NavItem[];
  pathname: string;
  collapsed: boolean;
  onNavigate: () => void;
}) {
  return (
    <div className="mb-3">
      {label && !collapsed ? (
        <p className="mb-1 px-2 text-[10px] font-semibold uppercase tracking-[0.12em] text-crm-muted">{label}</p>
      ) : null}
      <div className="space-y-0.5">
        {items.map((item) => {
          const Icon = item.icon;
          const active = isActive(pathname, item);
          return (
            <Link
              key={item.href}
              href={item.href}
              onClick={onNavigate}
              title={collapsed ? item.label : undefined}
              className={`group flex h-8 items-center gap-2 rounded-md px-2 text-[12px] font-medium transition ${
                active
                  ? "bg-crm-active text-crm-text"
                  : "text-crm-muted hover:bg-crm-hover hover:text-crm-text"
              } ${collapsed ? "justify-center" : ""}`}
            >
              <Icon className="h-4 w-4 shrink-0" strokeWidth={active ? 2.1 : 1.8} />
              {!collapsed ? <span className="truncate">{item.label}</span> : null}
              {active && !collapsed ? <span className="ml-auto h-1.5 w-1.5 rounded-full bg-vermillion" /> : null}
            </Link>
          );
        })}
      </div>
    </div>
  );
}

type PaletteAction = {
  id: string;
  label: string;
  hint?: string;
  icon: LucideIcon;
  href?: string;
  run?: () => void;
  group: "Records" | "Go to" | "Create" | "Ask";
};

function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const router = useRouter();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [records, setRecords] = useState<PaletteAction[]>([]);
  const inputRef = useRef<HTMLInputElement>(null);

  const actions = useMemo<PaletteAction[]>(
    () => [
      ...FAVORITES.map((item) => ({ id: item.href, label: item.label, icon: item.icon, href: item.href, group: "Go to" as const })),
      ...WORKSPACE.map((item) => ({ id: item.href, label: item.label, icon: item.icon, href: item.href, group: "Go to" as const })),
      ...BOTTOM.map((item) => ({ id: item.href, label: item.label, icon: item.icon, href: item.href, group: "Go to" as const })),
      { id: "new-customer", label: "New customer", hint: "Speak or type", icon: Users, href: "/voice", group: "Create" },
      { id: "new-bill", label: "New bill", hint: "Start a bill", icon: Receipt, href: "/voice", group: "Create" },
      { id: "add-stock", label: "Add stock", hint: "Purchase or opening stock", icon: Package, href: "/voice", group: "Create" },
      { id: "record-payment", label: "Record payment", hint: "Udhaar payment", icon: Wallet, href: "/voice", group: "Create" },
      { id: "ask", label: "Ask Vocalflow", hint: "Use the microphone", icon: Mic, href: "/voice", group: "Ask" },
    ],
    [],
  );

  useEffect(() => {
    const q = query.trim();
    // Drop stale record results immediately when the query changes; otherwise
    // pressing Enter before the next debounce can open the previous result.
    setRecords([]);
    if (q.length < 2) {
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      api.search(q)
        .then((result) => {
          if (cancelled) return;
          const rows: PaletteAction[] = [
            ...result.customers.map((customer) => ({
              id: `customer-${customer.id}`, label: customer.name,
              hint: customer.phone || "Customer", icon: Users,
              href: `/customers/${customer.id}`, group: "Records" as const,
            })),
            ...result.items.map((item) => ({
              id: `item-${item.id}`, label: item.name,
              hint: `${item.qty_on_hand} ${item.unit}`, icon: Package,
              href: `/stock/${item.id}`, group: "Records" as const,
            })),
            ...result.invoices.map((invoice) => ({
              id: `invoice-${invoice.id}`, label: invoice.number,
              hint: invoice.customer_name, icon: Receipt,
              href: `/invoices/${invoice.id}`, group: "Records" as const,
            })),
          ];
          setRecords(rows);
        })
        .catch(() => setRecords([]));
    }, 180);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [query]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const staticRows = q
      ? actions.filter((action) => `${action.label} ${action.group} ${action.hint ?? ""}`.toLowerCase().includes(q))
      : actions;
    const recordRows = q.length >= 2
      ? records.filter((row) => `${row.label} ${row.hint ?? ""}`.toLowerCase().includes(q))
      : [];
    return [...recordRows, ...staticRows];
  }, [actions, query, records]);

  useEffect(() => {
    if (open) {
      setQuery("");
      setRecords([]);
      setActive(0);
      window.setTimeout(() => inputRef.current?.focus(), 30);
    }
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
      if (event.key === "ArrowDown") {
        event.preventDefault();
        setActive((index) => Math.min(index + 1, filtered.length - 1));
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        setActive((index) => Math.max(index - 1, 0));
      }
      if (event.key === "Enter" && filtered[active]) {
        event.preventDefault();
        const action = filtered[active];
        onClose();
        if (action.href) router.push(action.href);
        action.run?.();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [active, filtered, onClose, open, router]);

  if (!open) return null;

  const groups: PaletteAction["group"][] = ["Records", "Go to", "Create", "Ask"];

  return (
    <div className="fixed inset-0 z-[70] flex items-start justify-center bg-black/30 px-3 pt-[12vh] backdrop-blur-sm" onMouseDown={onClose}>
      <div
        className="crm-rise w-full max-w-[560px] overflow-hidden rounded-xl border border-crm-line bg-white shadow-2xl"
        onMouseDown={(event) => event.stopPropagation()}
      >
        <div className="flex items-center gap-2 border-b border-crm-line px-3">
          <Search className="h-4 w-4 text-crm-muted" />
          <input
            ref={inputRef}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setActive(0);
            }}
            placeholder="Search pages, actions, customers…"
            className="h-11 flex-1 bg-transparent text-[13px] outline-none placeholder:text-crm-muted"
            aria-label="Command palette search"
          />
          <kbd className="rounded border border-crm-line bg-crm-hover px-1.5 py-0.5 text-[10px] text-crm-muted">esc</kbd>
        </div>
        <div className="crm-scroll max-h-[380px] overflow-y-auto p-1.5">
          {groups.map((group) => {
            const rows = filtered.filter((action) => action.group === group);
            if (rows.length === 0) return null;
            return (
              <div key={group} className="mb-1">
                <p className="px-2 py-1 text-[10px] font-semibold uppercase tracking-[0.12em] text-crm-muted">{group}</p>
                {rows.map((action) => {
                  const index = filtered.indexOf(action);
                  const Icon = action.icon;
                  return (
                    <button
                      key={action.id}
                      onMouseEnter={() => setActive(index)}
                      onClick={() => {
                        onClose();
                        if (action.href) router.push(action.href);
                        action.run?.();
                      }}
                      className={`flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-[12px] transition ${
                        index === active ? "bg-crm-active text-crm-text" : "text-crm-muted hover:bg-crm-hover"
                      }`}
                    >
                      <Icon className="h-4 w-4" />
                      <span className="flex-1">{action.label}</span>
                      {action.hint ? <span className="text-[10px] text-crm-muted">{action.hint}</span> : null}
                      {index === active ? <span className="text-[10px] text-crm-muted">↵</span> : null}
                    </button>
                  );
                })}
              </div>
            );
          })}
          {filtered.length === 0 ? (
            <div className="px-3 py-8 text-center text-[12px] text-crm-muted">
              No results. Try “customers”, “new bill” or “ask”.
            </div>
          ) : null}
        </div>
        <div className="flex items-center gap-3 border-t border-crm-line px-3 py-2 text-[10px] text-crm-muted">
          <span className="flex items-center gap-1"><Command className="h-3 w-3" /> K</span>
          <span>↑↓ navigate</span>
          <span>↵ open</span>
          <span className="ml-auto flex items-center gap-1"><CircleHelp className="h-3 w-3" /> Voice from anywhere</span>
        </div>
      </div>
    </div>
  );
}
