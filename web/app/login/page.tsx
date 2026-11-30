"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api, ApiError, destination } from "@/lib/api";
import { ErrorNote, Field, Wordmark } from "@/components/ui";

export default function LoginPage() {
  const router = useRouter();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const me = await api.login({ email, password });
      window.location.replace(destination(me));
    } catch (err) {
      setError(
        err instanceof ApiError && err.status === 401
          ? "Email or password is incorrect."
          : "Could not sign in. Try again.",
      );
      setBusy(false);
    }
  }

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-md flex-col px-6 py-8">
      <Wordmark />

      <div className="mt-10">
        <p className="text-sm text-muted">Welcome back</p>
        <h1 className="mt-2 text-3xl font-semibold tracking-tight">Sign in</h1>
      </div>

      <form onSubmit={onSubmit} className="mt-8 space-y-5">
        <Field
          label="Email"
          name="email"
          type="email"
          inputMode="email"
          autoComplete="email"
          required
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          placeholder="rakesh@example.com"
        />
        <Field
          label="Password"
          name="password"
          type="password"
          autoComplete="current-password"
          required
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder="••••••••"
        />

        {error ? <ErrorNote>{error}</ErrorNote> : null}

        <button
          type="submit"
          disabled={busy}
          className="h-14 w-full rounded-2xl bg-vermillion text-lg font-semibold text-white transition hover:bg-vermillion-dark disabled:opacity-60"
        >
          {busy ? "Signing in…" : "Sign in"}
        </button>
      </form>

      <p className="mt-6 text-center text-sm text-muted">
        New here?{" "}
        <Link href="/signup" className="font-medium text-ink underline">
          Create an account
        </Link>
      </p>

      <p className="mt-auto pt-10 text-center text-xs leading-relaxed text-muted">
        Forgot your password? Self-service reset is not available yet — contact support.
      </p>
    </main>
  );
}
