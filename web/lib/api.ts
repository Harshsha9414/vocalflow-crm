export const apiBase = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";
const API_BASE = apiBase;

export type Step = "language" | "company_name" | "industry" | "upi" | "done";

export type Onboarding = {
  required: boolean;
  step: Step;
};

export type OnboardingAnswer = {
  value: string;
  valid: boolean;
  confidence: number;
  source: "llm" | "deterministic" | "fallback";
  reason?: string;
};

export type Business = {
  id: string;
  name: string;
  industry?: string;
  ui_language?: string;
  voice_language?: string;
  tts_provider?: string;
  gst_enabled: boolean;
  gst_inclusive: boolean;
  gstin?: string;
  state_code?: string;
  phone?: string;
  upi_id?: string;
  upi_deferred: boolean;
  invoice_prefix?: string;
  address: Record<string, string>;
};

export type Me = {
  user: {
    id: string;
    email: string;
    name: string;
    voice_verification_enabled: boolean;
    voice_enrolled_at?: string;
  };
  business: Business | null;
  onboarding: Onboarding;
};

export type VoiceEnrollResult = {
  enabled: boolean;
  enrolled_at: string;
  chunks_averaged: number;
};

export type VoiceDisableResult = {
  enabled: boolean;
  voiceprint_deleted: boolean;
  warning?: string;
};

export type ProviderInfo = {
  name: string;
  available: boolean;
  reason?: string;
};

export type Meta = {
  version: string;
  env: string;
  modes: {
    stt: ProviderInfo & { languages?: string[]; default_language?: string; model?: string };
    tts: ProviderInfo;
    llm: ProviderInfo & { model?: string };
  };
  silent_mode: boolean;
  demo_mode: boolean;
  refine?: boolean;
  voice_verification?: { available: boolean };
};

export type Customer = {
  id: string;
  name: string;
  phone?: string;
  email?: string;
  address?: Record<string, string>;
  is_walkin: boolean;
  balance_paise: number;
  created_via: string;
  created_at: string;
  lifetime_sales_paise?: number;
  open_bills?: number;
  average_bill_paise?: number;
  last_purchase_at?: string;
};

export type AnalyticsPoint = { label: string; value: number };
export type AnalyticsAging = { label: string; value: number; count: number };
export type AnalyticsCustomer = { id?: string; name: string; sales_paise: number; due_paise: number; bills: number };
export type AnalyticsItem = { name: string; qty: number; unit: string; revenue_paise: number };
export type AnalyticsMode = { mode: string; amount_paise: number; count: number };
export type Analytics = {
  range: string;
  from: string;
  to: string;
  kpis: {
    sales_paise: number;
    previous_sales_paise: number;
    sales_delta_pct: number;
    collected_paise: number;
    outstanding_paise: number;
    overdue_paise: number;
    gst_paise: number;
    stock_value_paise: number;
    average_bill_paise: number;
    bills: number;
    customers: number;
    new_customers: number;
    repeat_customers: number;
    low_stock: number;
    out_of_stock: number;
    payments: number;
    unpaid_bills: number;
  };
  sales_series: AnalyticsPoint[];
  collection_series: AnalyticsPoint[];
  aging: AnalyticsAging[];
  top_customers: AnalyticsCustomer[];
  top_items: AnalyticsItem[];
  payment_modes: AnalyticsMode[];
  gst: { taxable_paise: number; cgst_paise: number; sgst_paise: number; igst_paise: number };
  inventory: {
    stock_value_paise: number;
    low_stock: AnalyticsItem[];
    out_of_stock: AnalyticsItem[];
    dead_stock: AnalyticsItem[];
  };
  generated_at: string;
};

export type ActivityEvent = {
  id: string;
  type: "bills" | "payments" | "customers" | "stock" | "notes" | string;
  title: string;
  detail: string;
  date: string;
  href: string;
  amount_paise?: number;
  tone: "neutral" | "good" | "warn" | "accent";
  revert?: { enabled: boolean; reason?: string };
};

export type Note = {
  id: string;
  customer_id: string;
  body: string;
  created_via: string;
  created_at: string;
};

export type InvoiceLine = {
  item_id?: string;
  name: string;
  qty: number;
  unit: string;
  amount_mode: string;
  rate_paise: number;
  line_amount_paise: number;
  rate_is_derived: boolean;
  gst_rate_bp: number;
  taxable_paise: number;
  cgst_paise: number;
  sgst_paise: number;
  igst_paise: number;
  line_total_paise: number;
};

export type Invoice = {
  id: string;
  number: string;
  fy: string;
  seq: number;
  customer_id: string;
  is_walkin: boolean;
  customer_snapshot: { name: string; phone?: string; gstin?: string; state_code?: string };
  lines: InvoiceLine[];
  gst_enabled: boolean;
  gst_inclusive: boolean;
  place_of_supply?: string;
  subtotal_paise: number;
  tax_paise: number;
  cgst_paise: number;
  sgst_paise: number;
  igst_paise: number;
  round_off_paise: number;
  total_paise: number;
  advance_applied_paise: number;
  receivable_paise: number;
  amount_in_words: string;
  status: string;
  paid_paise: number;
  voided_at?: string;
  void_reason?: string;
  issued_at: string;
  created_at: string;
};

export type StockMovement = {
  id: string;
  item_id: string;
  type: string;
  qty_delta: number;
  qty_before: number;
  qty_after: number;
  unit: string;
  unit_price_paise: number;
  total_paise: number;
  reason?: string;
  created_at: string;
};

export type Payment = {
  id: string;
  customer_id: string;
  customer_name: string;
  amount_paise: number;
  mode: string;
  reference?: string;
  unallocated_paise: number;
  allocations: { invoice_id: string; amount_paise: number }[];
  allocation_count: number;
  received_at: string;
  voided?: boolean;
};

export type LedgerEntry = {
  id: string;
  entry_type: "debit" | "credit" | string;
  amount_paise: number;
  reason: string;
  reference_kind?: string;
  reference_id?: string;
  running_balance_paise: number;
  created_at: string;
};

export type Statement = {
  customer: Customer;
  entries: LedgerEntry[];
  invoices: Invoice[];
  balance_paise: number;
};

export type SalesSummary = {
  period: string;
  label_hi: string;
  from: string;
  to: string;
  total_paise: number;
  count: number;
};

export type Item = {
  id: string;
  name: string;
  unit: string;
  unit_kind: string;
  qty_on_hand: number;
  low_stock_threshold: number;
  cost_price_paise: number;
  sell_price_paise: number;
  gst_rate_bp: number;
  created_at: string;
};

export class ApiError extends Error {
  status: number;
  code: string;
  details?: unknown;

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    credentials: "include",
    cache: "no-store",
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
  });

  if (res.status === 204) {
    return undefined as T;
  }

  const body = await res.json().catch(() => null);

  if (!res.ok) {
    const err = (body as { error?: { code?: string; message?: string; details?: unknown } } | null)?.error;
    throw new ApiError(
      res.status,
      err?.code ?? "UNKNOWN",
      err?.message ?? "Something went wrong.",
      err?.details,
    );
  }

  return body as T;
}

export const api = {
  meta: () => request<Meta>("/v1/meta"),

  signup: (body: {
    email: string;
    password: string;
    name: string;
    consent_accepted: boolean;
    consent_version: string;
  }) => request<Me>("/v1/auth/signup", { method: "POST", body: JSON.stringify(body) }),

  login: (body: { email: string; password: string }) =>
    request<Me>("/v1/auth/login", { method: "POST", body: JSON.stringify(body) }),

  logout: () => request<void>("/v1/auth/logout", { method: "POST" }),

  me: () => request<Me>("/v1/me"),

  patchBusiness: (body: Record<string, unknown>) =>
    request<Me>("/v1/me/business", { method: "PATCH", body: JSON.stringify(body) }),

  // Multipart upload on its own fetch: the browser must set the
  // Content-Type boundary itself, so the JSON `request` helper can't be used.
  enrollVoice: async (blob: Blob, filename: string) => {
    const form = new FormData();
    form.append("audio", blob, filename);
    const res = await fetch(`${API_BASE}/v1/me/voice/enroll`, {
      method: "POST",
      credentials: "include",
      cache: "no-store",
      body: form,
    });
    const body = await res.json().catch(() => null);
    if (!res.ok) {
      const err = (body as { error?: { code?: string; message?: string; details?: unknown } } | null)?.error;
      throw new ApiError(
        res.status,
        err?.code ?? "UNKNOWN",
        err?.message ?? "Could not save your voice recording.",
        err?.details,
      );
    }
    return body as VoiceEnrollResult;
  },

  disableVoice: () =>
    request<VoiceDisableResult>("/v1/me/voice", { method: "DELETE" }),

  interpretOnboarding: (body: {
    step: Exclude<Step, "done">;
    transcript: string;
    language: string;
  }) =>
    request<OnboardingAnswer>("/v1/onboarding/interpret", {
      method: "POST",
      body: JSON.stringify(body),
    }),

  skipOnboardingStep: (step: Exclude<Step, "done">) =>
    request<Me>("/v1/onboarding/skip", {
      method: "POST",
      body: JSON.stringify({ step }),
    }),

  listCustomers: () => request<{ customers: Customer[] }>("/v1/customers"),
  listItems: () => request<{ items: Item[] }>("/v1/items"),
  listPayments: () => request<{ payments: Payment[] }>("/v1/payments"),
  analytics: (range: string) => request<Analytics>(`/v1/analytics?range=${encodeURIComponent(range)}`),
  activity: (type = "all", limit = 100) =>
    request<{ events: ActivityEvent[] }>(`/v1/activity?type=${encodeURIComponent(type)}&limit=${limit}`),
  search: (q: string) =>
    request<{
      customers: { id: string; name: string; phone?: string; balance_paise: number }[];
      items: { id: string; name: string; unit: string; qty_on_hand: number; low: boolean }[];
      invoices: { id: string; number: string; customer_name: string; total_paise: number; status: string }[];
    }>(`/v1/search?q=${encodeURIComponent(q)}`),
  listNotes: (customerId: string) => request<{ notes: Note[] }>(`/v1/customers/${customerId}/notes`),
  createNote: (customerId: string, body: string) =>
    request<Note>(`/v1/customers/${customerId}/notes`, { method: "POST", body: JSON.stringify({ body }) }),
  deleteNote: (customerId: string, noteId: string) =>
    request<void>(`/v1/customers/${customerId}/notes/${noteId}`, { method: "DELETE" }),
  deleteCustomer: (customerId: string) =>
    request<void>(`/v1/customers/${customerId}`, { method: "DELETE" }),
  getItem: (id: string) => request<{ item: Item; movements: StockMovement[] }>(`/v1/items/${id}`),
  deleteItem: (id: string) => request<void>(`/v1/items/${id}`, { method: "DELETE" }),
  voidPayment: (id: string) => request<Payment>(`/v1/payments/${id}/void`, { method: "POST" }),

  listInvoices: () => request<{ invoices: Invoice[] }>("/v1/invoices"),
  getInvoice: (id: string) => request<Invoice>(`/v1/invoices/${id}`),
  getStatement: (customerId: string) =>
    request<Statement>(`/v1/customers/${customerId}/ledger`),

  salesSummary: (period: string) =>
    request<SalesSummary>(`/v1/queries/sales?period=${encodeURIComponent(period)}`),
  lowStock: () => request<{ items: Item[] }>("/v1/queries/low-stock"),

  seedDemo: () => request<{ items: number; customers: number }>("/v1/demo/seed", { method: "POST" }),
  purgeDemo: () => request<void>("/v1/demo", { method: "DELETE" }),
  voidInvoice: (id: string, reason: string) =>
    request<Invoice>(`/v1/invoices/${id}/void`, {
      method: "POST",
      body: JSON.stringify({ reason }),
    }),
};

export async function getMe(): Promise<Me | null> {
  try {
    return await api.me();
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return null;
    throw err;
  }
}

export function destination(me: Me): string {
  if (!me.onboarding.required) return "/app";
  return "/onboarding";
}
