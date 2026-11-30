export function inr(paise: number): string {
  return new Intl.NumberFormat("en-IN", {
    style: "currency",
    currency: "INR",
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  }).format(paise / 100);
}

export function qty(value: number): string {
  return new Intl.NumberFormat("en-IN", { maximumFractionDigits: 3 }).format(value);
}

/**
 * Current amount due on an invoice. `receivable_paise` is the amount after any
 * advance was applied; `paid_paise` is money received since. Void bills owe
 * nothing regardless of the frozen snapshot.
 */
export function invoiceDue(invoice: {
  receivable_paise: number;
  paid_paise: number;
  status: string;
}): number {
  if (invoice.status === "void") return 0;
  return Math.max(0, invoice.receivable_paise - invoice.paid_paise);
}
