"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api, ApiError, destination, getMe } from "@/lib/api";
import { CONSENT_VERSION } from "@/lib/copy";
import { ErrorNote, Field, Wordmark } from "@/components/ui";

export default function SignupPage() {
  const router = useRouter();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [consent, setConsent] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api.signup({
        name,
        email,
        password,
        consent_accepted: consent,
        consent_version: CONSENT_VERSION,
      });
      // Verify the cookie is actually usable before leaving the form. A hard
      // navigation makes the first authenticated page reload its session from
      // scratch instead of relying on a client-router race.
      const me = await getMe();
      if (!me) {
        setError("Account created, but this browser did not keep the session cookie. Allow cookies for localhost and sign in.");
        setBusy(false);
        return;
      }
      window.location.replace(destination(me));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Something went wrong. Try again.");
      setBusy(false);
    }
  }

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-md flex-col px-6 py-8">
      <Wordmark />

      <div className="mt-10">
        <p className="text-sm text-muted">Create account</p>
        <h1 className="mt-2 text-3xl font-semibold tracking-tight">Let&apos;s get started</h1>
        <p className="mt-3 text-sm leading-relaxed text-muted">
          Just an email and password. The next step asks for your business details by voice.
        </p>
      </div>

      <form onSubmit={onSubmit} className="mt-8 space-y-5">
        <Field
          label="Your name"
          name="name"
          autoComplete="name"
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Rakesh Sharma"
        />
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
          hint="at least 8 characters"
          name="password"
          type="password"
          autoComplete="new-password"
          minLength={8}
          required
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder="••••••••"
        />

        <label className="flex cursor-pointer items-start gap-3 rounded-2xl border border-line bg-white p-4">
          <input
            type="checkbox"
            checked={consent}
            onChange={(e) => setConsent(e.target.checked)}
            className="mt-1 h-5 w-5 accent-vermillion"
            required
          />
          <span className="text-xs leading-relaxed text-muted">
            I accept Vocalflow&apos;s <span className="text-ink underline">terms</span> and{" "}
            <span className="text-ink underline">privacy notice</span>. When a cloud speech
            provider is configured (Deepgram, Groq or Sarvam), the audio of a turn is sent to that
            provider for transcription. Recordings are not stored — only the transcript.
          </span>
        </label>

        {error ? <ErrorNote>{error}</ErrorNote> : null}

        <button
          type="submit"
          disabled={busy}
          className="h-14 w-full rounded-2xl bg-vermillion text-lg font-semibold text-white transition hover:bg-vermillion-dark disabled:opacity-60"
        >
          {busy ? "Creating…" : "Create account"}
        </button>
      </form>

      <p className="mt-6 text-center text-sm text-muted">
        Already have an account?{" "}
        <Link href="/login" className="font-medium text-ink underline">
          Sign in
        </Link>
      </p>
    </main>
  );
}
