import Link from "next/link";
import { Wordmark } from "@/components/ui";

export default function Home() {
  return (
    <main className="min-h-dvh">
      <header className="mx-auto flex max-w-5xl items-center justify-between px-6 py-6">
        <Wordmark />
        <Link
          href="/login"
          className="rounded-full border border-line bg-white px-4 py-2 text-sm font-medium transition hover:border-ink"
        >
          Sign in
        </Link>
      </header>

      <section className="mx-auto grid max-w-5xl gap-16 px-6 pb-24 pt-8 md:grid-cols-[1.1fr_0.9fr] md:items-center md:pt-16">
        <div>
          <p className="mb-6 inline-flex items-center gap-2 rounded-full border border-line bg-white px-3 py-1.5 text-xs font-medium text-muted">
            <span className="h-1.5 w-1.5 rounded-full bg-teal" aria-hidden />
            Built for Indian shop owners
          </p>

          <h1 className="text-[3.25rem] font-semibold leading-[1.04] tracking-tight md:text-[4.5rem]">
            Speak.
            <br />
            Your books are done.
          </h1>

          <p className="mt-6 max-w-md text-lg leading-relaxed text-muted">
            Add a customer, add stock, make a bill — by speaking. No forms, no Excel, no typing.
          </p>

          <div className="mt-9 flex flex-wrap items-center gap-3">
            <Link
              href="/signup"
              className="inline-flex h-14 items-center gap-3 rounded-2xl bg-vermillion px-7 text-lg font-semibold text-white transition hover:bg-vermillion-dark"
            >
              Get started
              <span aria-hidden>→</span>
            </Link>
            <Link
              href="/login"
              className="inline-flex h-14 items-center rounded-2xl border border-line bg-white px-6 text-base font-medium transition hover:border-ink"
            >
              I already have an account
            </Link>
          </div>

          <ul className="mt-10 grid gap-2 text-sm text-muted">
            <li>· Works with no API key at all</li>
            <li>· English voice out of the box; Hindi/Hinglish with a remote STT key</li>
            <li>· Every entry is read back before it is saved</li>
          </ul>
        </div>

        <div className="relative">
          <div className="absolute -inset-6 -z-10 rounded-[2.5rem] bg-gradient-to-br from-vermillion/10 via-transparent to-teal/10 blur-2xl" />
          <div className="rotate-[-1.5deg] rounded-[1.75rem] border border-line bg-white p-6 shadow-card">
            <div className="flex items-center justify-between border-b border-line pb-4">
              <div>
                <p className="text-xs uppercase tracking-[0.18em] text-muted">Invoice</p>
                <p className="mt-1 text-lg font-semibold">Sharma Hardware</p>
              </div>
              <span className="rounded-full bg-teal-soft px-3 py-1 text-xs font-medium text-teal">
                #0001
              </span>
            </div>

            <div className="divide-y divide-line/70">
              {[
                ["Rice", "10 kg", "₹1,000"],
                ["Wheat", "25 kg", "₹1,125"],
                ["Cement", "2 bags", "₹760"],
              ].map(([item, qty, amount]) => (
                <div key={item} className="flex items-baseline justify-between py-3">
                  <span className="text-base">{item}</span>
                  <span className="text-sm text-muted">{qty}</span>
                  <span className="tabular text-base font-medium">{amount}</span>
                </div>
              ))}
            </div>

            <div className="mt-4 flex items-baseline justify-between border-t border-ink pt-4">
              <span className="text-sm text-muted">Total</span>
              <span className="tabular text-2xl font-semibold">₹2,885.00</span>
            </div>
          </div>

          <div className="mt-5 flex items-center gap-3 rounded-2xl border border-line bg-white px-4 py-3 shadow-card">
            <span className="relative flex h-9 w-9 items-center justify-center rounded-full bg-vermillion text-white">
              <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-vermillion opacity-20" />
              <span className="text-sm" aria-hidden>
                ●
              </span>
            </span>
            <div className="min-w-0">
              <p className="truncate text-sm font-medium">“Ten kilos of rice for Sharma ji…”</p>
              <p className="text-xs text-muted">Listening…</p>
            </div>
          </div>
        </div>
      </section>

      <section className="border-t border-line bg-white/60">
        <div className="mx-auto grid max-w-5xl gap-px px-6 py-14 sm:grid-cols-3">
          {[
            ["Customers", "Add a name and number by speaking. Everything else can wait."],
            ["Stock", "“Five hundred kilos of wheat” — the app asks whether that is a rate or a total."],
            ["Billing", "GST bill, UPI QR, PDF — all by voice."],
          ].map(([title, body]) => (
            <div key={title} className="px-2 py-6 sm:px-6">
              <h2 className="text-2xl font-semibold">{title}</h2>
              <p className="mt-3 text-sm leading-relaxed text-muted">{body}</p>
            </div>
          ))}
        </div>
      </section>

      <footer className="mx-auto max-w-5xl px-6 py-10 text-xs text-muted">
        Vocalflow · MVP · {new Date().getFullYear()}
      </footer>
    </main>
  );
}
