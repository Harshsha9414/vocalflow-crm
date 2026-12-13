"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api, ApiError, getMe, type Business, type Me, type Meta } from "@/lib/api";
import { INDUSTRIES } from "@/lib/copy";
import { normalizeLang, translator } from "@/lib/i18n";
import { ErrorNote, Field } from "@/components/ui";
import { PageHeader } from "@/components/crm/ui";

type Form = {
  name: string;
  industry: string;
  phone: string;
  upi_id: string;
  gstin: string;
  state_code: string;
  invoice_prefix: string;
  gst_enabled: boolean;
  gst_inclusive: boolean;
  ui_language: string;
  voice_language: string;
  tts_provider: string;
  line1: string;
  line2: string;
  city: string;
  state: string;
  pincode: string;
};

function toForm(b?: Business | null): Form {
  return {
    name: b?.name ?? "",
    industry: b?.industry ?? "",
    phone: b?.phone ?? "",
    upi_id: b?.upi_id ?? "",
    gstin: b?.gstin ?? "",
    state_code: b?.state_code ?? "",
    invoice_prefix: b?.invoice_prefix ?? "",
    gst_enabled: b?.gst_enabled ?? false,
    gst_inclusive: b?.gst_inclusive ?? false,
    ui_language: b?.ui_language || "en",
    voice_language: b?.voice_language || "en",
    tts_provider: b?.tts_provider || "off",
    line1: b?.address?.line1 ?? "",
    line2: b?.address?.line2 ?? "",
    city: b?.address?.city ?? "",
    state: b?.address?.state ?? "",
    pincode: b?.address?.pincode ?? "",
  };
}

function recordingExtension(mimeType: string): string {
  const mime = mimeType.toLowerCase();
  if (mime.includes("webm")) return "webm";
  if (mime.includes("ogg") || mime.includes("opus")) return "ogg";
  if (mime.includes("mp4")) return "m4a";
  if (mime.includes("wav")) return "wav";
  return "webm";
}

const RECORD_SECONDS = 10;

function VoiceLockSettings({
  enabled,
  available,
}: {
  enabled: boolean;
  available: boolean | null;
}) {
  const [showRecorder, setShowRecorder] = useState(false);
  const [recording, setRecording] = useState(false);
  const [secondsLeft, setSecondsLeft] = useState(RECORD_SECONDS);
  const [blob, setBlob] = useState<Blob | null>(null);
  const [blobURL, setBlobURL] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const streamRef = useRef<MediaStream | null>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const timerRef = useRef<number | null>(null);
  const blobURLRef = useRef<string | null>(null);
  const discardedRef = useRef(false);

  function setURL(url: string | null) {
    blobURLRef.current = url;
    setBlobURL(url);
  }

  function clearTimer() {
    if (timerRef.current !== null) {
      window.clearInterval(timerRef.current);
      timerRef.current = null;
    }
  }

  function stopStream() {
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = null;
  }

  function stopRecording() {
    const recorder = recorderRef.current;
    if (recorder && recorder.state !== "inactive") {
      recorder.stop();
    }
  }

  function discardRecording() {
    // A stop already in flight must not resurrect the blob afterwards.
    discardedRef.current = true;
    if (blobURLRef.current) URL.revokeObjectURL(blobURLRef.current);
    setURL(null);
    setBlob(null);
    chunksRef.current = [];
  }

  async function startRecording() {
    setError(null);
    discardRecording();
    if (
      typeof navigator === "undefined" ||
      !navigator.mediaDevices?.getUserMedia ||
      typeof MediaRecorder === "undefined"
    ) {
      setError("This browser cannot record. Try Chrome.");
      return;
    }
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
          channelCount: 1,
        },
      });
    } catch {
      setError("Microphone permission is needed to record your voice.");
      return;
    }
    streamRef.current = stream;
    const candidates = [
      "audio/webm;codecs=opus",
      "audio/webm",
      "audio/ogg;codecs=opus",
      "audio/mp4",
    ];
    const mimeType = candidates.find((candidate) => {
      try {
        return MediaRecorder.isTypeSupported(candidate);
      } catch {
        return false;
      }
    });
    const recorder = mimeType
      ? new MediaRecorder(stream, { mimeType })
      : new MediaRecorder(stream);
    recorderRef.current = recorder;
    chunksRef.current = [];
    recorder.ondataavailable = (event) => {
      if (event.data.size > 0) chunksRef.current.push(event.data);
    };
    recorder.onstop = () => {
      clearTimer();
      stopStream();
      recorderRef.current = null;
      setRecording(false);
      if (discardedRef.current) return;
      const type = recorder.mimeType || mimeType || "audio/webm";
      const recorded = new Blob(chunksRef.current, { type });
      chunksRef.current = [];
      setBlob(recorded);
      setURL(URL.createObjectURL(recorded));
    };
    const startedAt = Date.now();
    discardedRef.current = false;
    setSecondsLeft(RECORD_SECONDS);
    setRecording(true);
    recorder.start();
    timerRef.current = window.setInterval(() => {
      const elapsed = (Date.now() - startedAt) / 1000;
      setSecondsLeft(Math.max(0, Math.ceil(RECORD_SECONDS - elapsed)));
      if (elapsed >= RECORD_SECONDS) stopRecording();
    }, 100);
  }

  async function confirmRecording() {
    if (!blob) return;
    setBusy(true);
    setError(null);
    try {
      await api.enrollVoice(blob, `recording.${recordingExtension(blob.type)}`);
      // A reload gives every open voice socket the new lock setting.
      window.location.reload();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save your voice recording. Try again.");
    } finally {
      setBusy(false);
    }
  }

  async function turnOff() {
    setBusy(true);
    setError(null);
    try {
      await api.disableVoice();
      window.location.reload();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not turn off voice lock. Try again.");
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    return () => {
      discardedRef.current = true;
      clearTimer();
      try {
        recorderRef.current?.stop();
      } catch {
        /* already stopped */
      }
      stopStream();
      if (blobURLRef.current) URL.revokeObjectURL(blobURLRef.current);
    };
    // Runs once, on unmount.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (available === null) return null;
  if (!available) {
    return (
      <div className="mt-4 rounded-md border border-crm-line px-3 py-2.5 text-sm text-muted">
        Voice recognition is not configured on this server.
      </div>
    );
  }

  const canStopEarly = secondsLeft <= RECORD_SECONDS - 2;

  return (
    <div className="mt-4 rounded-md border border-crm-line px-3 py-3">
      {enabled ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <p className="text-sm font-medium">Voice lock is on</p>
            <p className="text-xs text-muted">
              Only your recorded voice can run voice commands on this account.
            </p>
          </div>
          <div className="flex gap-2">
            <button
              type="button"
              disabled={busy || recording}
              onClick={() => {
                setShowRecorder(true);
                setError(null);
              }}
              className="inline-flex h-8 items-center rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover disabled:opacity-60"
            >
              Record again
            </button>
            <button
              type="button"
              disabled={busy || recording}
              onClick={() => void turnOff()}
              className="inline-flex h-8 items-center rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover disabled:opacity-60"
            >
              {busy ? "Turning off…" : "Turn off"}
            </button>
          </div>
        </div>
      ) : (
        <label className="flex items-center justify-between gap-4">
          <span>
            <span className="block text-sm font-medium">
              Enable voice recognition (speaker verification)
            </span>
            <span className="text-xs text-muted">
              Only your voice can run voice commands on this account.
            </span>
          </span>
          <input
            type="checkbox"
            checked={showRecorder}
            onChange={(e) => {
              const on = e.target.checked;
              setShowRecorder(on);
              setError(null);
              if (!on) {
                stopRecording();
                discardRecording();
              }
            }}
            className="h-5 w-5 accent-vermillion"
          />
        </label>
      )}

      {showRecorder ? (
        <div className="mt-4 space-y-3">
          <p className="text-sm text-muted">
            Record 10 seconds of your voice. Speak naturally, in any language.
            There is no fixed sentence.
          </p>

          {recording ? (
            <div className="flex flex-wrap items-center gap-3">
              <span className="text-sm font-medium tabular-nums">
                Recording… {secondsLeft}s
              </span>
              <button
                type="button"
                disabled={!canStopEarly}
                onClick={stopRecording}
                className="inline-flex h-8 items-center rounded-md bg-vermillion px-3 text-[12px] font-semibold text-white transition hover:bg-vermillion-dark disabled:opacity-60"
              >
                Stop
              </button>
              {!canStopEarly ? (
                <span className="text-xs text-muted">Keep speaking for at least 2 seconds.</span>
              ) : null}
            </div>
          ) : blob ? (
            <div className="space-y-3">
              {blobURL ? (
                <audio controls src={blobURL} className="w-full max-w-sm" />
              ) : null}
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void confirmRecording()}
                  className="inline-flex h-8 items-center rounded-md bg-vermillion px-3 text-[12px] font-semibold text-white transition hover:bg-vermillion-dark disabled:opacity-60"
                >
                  {busy ? "Saving…" : "Use this recording"}
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void startRecording()}
                  className="inline-flex h-8 items-center rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover disabled:opacity-60"
                >
                  Record again
                </button>
              </div>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => void startRecording()}
              className="inline-flex h-8 items-center rounded-md bg-vermillion px-3 text-[12px] font-semibold text-white transition hover:bg-vermillion-dark"
            >
              Start recording
            </button>
          )}

          {error ? <ErrorNote>{error}</ErrorNote> : null}
        </div>
      ) : error ? (
        <div className="mt-3">
          <ErrorNote>{error}</ErrorNote>
        </div>
      ) : null}
    </div>
  );
}

export default function SettingsPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [form, setForm] = useState<Form>(toForm());
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    Promise.all([getMe(), api.meta()])
      .then(([m, info]) => {
        if (!m) {
          router.replace("/login");
          return;
        }
        if (m.onboarding.required) {
          router.replace("/onboarding");
          return;
        }
        setMe(m);
        setMeta(info);
        setForm(toForm(m.business));
      })
      .catch((err) => {
        if (err instanceof ApiError && err.status === 401) router.replace("/login");
        else setError("Could not load settings.");
      });
  }, [router]);

  const lang = normalizeLang(form.ui_language);
  const t = useMemo(() => translator(lang), [lang]);
  const available = meta?.modes?.stt?.languages ?? ["en"];

  function set<K extends keyof Form>(key: K, value: Form[K]) {
    setForm((current) => ({ ...current, [key]: value }));
    setNotice(null);
  }

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const patch: Record<string, unknown> = {
        name: form.name.trim(),
        industry: form.industry,
        phone: form.phone.trim(),
        upi_id: form.upi_id.trim(),
        upi_deferred: form.upi_id.trim() === "",
        gstin: form.gstin.trim(),
        state_code: form.state_code.trim(),
        invoice_prefix: form.invoice_prefix.trim(),
        gst_enabled: form.gst_enabled,
        gst_inclusive: form.gst_inclusive,
        ui_language: form.ui_language,
        voice_language: form.voice_language,
        tts_provider: form.tts_provider,
        address: {
          line1: form.line1.trim(),
          line2: form.line2.trim(),
          city: form.city.trim(),
          state: form.state.trim(),
          pincode: form.pincode.trim(),
        },
      };
      const updated = await api.patchBusiness(patch);
      setMe(updated);
      setForm(toForm(updated.business));
      setNotice("Settings saved.");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save settings. Try again.");
    } finally {
      setBusy(false);
    }
  }

  async function logout() {
    await api.logout();
    router.replace("/");
  }

  if (!me) {
    return (
      <main className="mx-auto flex min-h-dvh max-w-3xl items-center px-6">
        <p className="text-sm text-muted">Loading settings…</p>
      </main>
    );
  }

  return (
    <main className="min-h-dvh">

      <div className="mx-auto max-w-5xl">
        <PageHeader
          eyebrow="Settings"
          title="Workspace settings"
          description="Everything you told me during voice setup can be changed here. Provider keys stay in the server environment and are never exposed to the browser."
          actions={<Link href="/app" className="inline-flex h-8 items-center rounded-md border border-crm-line bg-white px-3 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover">← Dashboard</Link>}
        />

        <div className="mt-5 grid gap-4 lg:grid-cols-[180px_1fr]">
          <aside className="hidden lg:block">
            <nav className="sticky top-20 space-y-0.5">
              {[
                ["workspace", "Workspace"],
                ["gst", "Billing & GST"],
                ["voice", "Voice"],
                ["account", "Account"],
              ].map(([anchor, label]) => (
                <a key={anchor} href={`#${anchor}`} className="block rounded-md px-2 py-1.5 text-[12px] text-crm-muted transition hover:bg-crm-hover hover:text-crm-text">
                  {label}
                </a>
              ))}
            </nav>
          </aside>
          <form onSubmit={save} className="settings-form space-y-3">
          <section id="workspace" className="crm-card scroll-mt-24 p-5">
            <h2 className="text-[13px] font-semibold text-crm-text">Business profile</h2>
            <div className="mt-5 grid gap-4 sm:grid-cols-2">
              <Field
                label="Business name"
                value={form.name}
                onChange={(e) => set("name", e.target.value)}
                required
              />
              <label className="block">
                <span className="mb-2 block text-base font-medium">Industry</span>
                <select
                  value={form.industry}
                  onChange={(e) => set("industry", e.target.value)}
                  className="h-14 w-full rounded-2xl border border-line bg-white px-4 text-base outline-none focus:border-ink"
                >
                  <option value="">Choose one</option>
                  {INDUSTRIES.map((industry) => (
                    <option key={industry.id} value={industry.id}>
                      {industry.en}
                    </option>
                  ))}
                </select>
              </label>
              <Field
                label="Phone"
                hint="10-digit mobile"
                value={form.phone}
                onChange={(e) => set("phone", e.target.value)}
                inputMode="tel"
              />
              <Field
                label="UPI ID"
                hint="used in the invoice QR"
                value={form.upi_id}
                onChange={(e) => set("upi_id", e.target.value)}
                placeholder="sharma@okaxis"
              />
              <Field
                label="Invoice prefix"
                hint="2–4 letters or digits"
                value={form.invoice_prefix}
                onChange={(e) => set("invoice_prefix", e.target.value.toUpperCase())}
                placeholder="SH"
              />
              <Field
                label="State code"
                hint="GST state code"
                value={form.state_code}
                onChange={(e) => set("state_code", e.target.value)}
                placeholder="27"
              />
            </div>

            <div className="mt-5 grid gap-4 sm:grid-cols-3">
              <Field
                label="Address line 1"
                value={form.line1}
                onChange={(e) => set("line1", e.target.value)}
              />
              <Field
                label="Address line 2"
                value={form.line2}
                onChange={(e) => set("line2", e.target.value)}
              />
              <Field label="City" value={form.city} onChange={(e) => set("city", e.target.value)} />
              <Field label="State" value={form.state} onChange={(e) => set("state", e.target.value)} />
              <Field
                label="PIN code"
                value={form.pincode}
                onChange={(e) => set("pincode", e.target.value)}
                inputMode="numeric"
              />
              <Field
                label="GSTIN"
                value={form.gstin}
                onChange={(e) => set("gstin", e.target.value.toUpperCase())}
                placeholder="27ABCDE1234F1Z5"
              />
            </div>

            <div id="gst" className="mt-6 grid scroll-mt-24 gap-3 sm:grid-cols-2">
              <label className="flex items-center justify-between gap-4 rounded-md border border-crm-line px-3 py-2.5">
                <span>
                  <span className="block text-sm font-medium">Charge GST on bills</span>
                  <span className="text-xs text-muted">Turn off for a simple non-GST bill.</span>
                </span>
                <input
                  type="checkbox"
                  checked={form.gst_enabled}
                  onChange={(e) => set("gst_enabled", e.target.checked)}
                  className="h-5 w-5 accent-vermillion"
                />
              </label>
              <label className="flex items-center justify-between gap-4 rounded-md border border-crm-line px-3 py-2.5">
                <span>
                  <span className="block text-sm font-medium">Prices include GST</span>
                  <span className="text-xs text-muted">Off means GST is added on top.</span>
                </span>
                <input
                  type="checkbox"
                  checked={form.gst_inclusive}
                  onChange={(e) => set("gst_inclusive", e.target.checked)}
                  className="h-5 w-5 accent-vermillion"
                />
              </label>
            </div>
          </section>

          <section id="voice" className="crm-card scroll-mt-24 p-5">
            <h2 className="text-[13px] font-semibold text-crm-text">Voice</h2>
            <div className="mt-5 grid gap-4 sm:grid-cols-3">
              <label className="block">
                <span className="mb-2 block text-base font-medium">App language</span>
                <select
                  value={form.ui_language}
                  onChange={(e) => set("ui_language", e.target.value)}
                  className="h-14 w-full rounded-2xl border border-line bg-white px-4 text-base outline-none focus:border-ink"
                >
                  <option value="en">English</option>
                  <option value="hi">हिंदी</option>
                  <option value="hinglish">Hinglish</option>
                </select>
              </label>
              <label className="block">
                <span className="mb-2 block text-base font-medium">Spoken input</span>
                <select
                  value={form.voice_language}
                  onChange={(e) => set("voice_language", e.target.value)}
                  className="h-14 w-full rounded-2xl border border-line bg-white px-4 text-base outline-none focus:border-ink"
                >
                  {available.includes("en") ? <option value="en">English</option> : null}
                  {available.includes("hi") ? <option value="hi">हिंदी</option> : null}
                  {available.includes("hinglish") ? <option value="hinglish">Hinglish</option> : null}
                </select>
              </label>
              <label className="block">
                <span className="mb-2 block text-base font-medium">Spoken prompts</span>
                <select
                  value={form.tts_provider}
                  onChange={(e) => set("tts_provider", e.target.value)}
                  className="h-14 w-full rounded-2xl border border-line bg-white px-4 text-base outline-none focus:border-ink"
                >
                  <option value="off">Off (silent)</option>
                  <option value="browser">Browser voice</option>
                  {meta?.modes.tts.name === "sarvam" ? <option value="sarvam">Sarvam</option> : null}
                </select>
              </label>
            </div>
            <div className="mt-4 rounded-2xl bg-paper px-4 py-3 text-xs leading-relaxed text-muted">
              <p>
                Speech to text: <strong>{meta?.modes?.stt?.name ?? "—"}</strong>
                {meta?.modes?.stt?.model ? ` · ${meta.modes.stt.model}` : ""}
              </p>
              <p className="mt-1">
                Transcript cleanup: <strong>{meta?.modes.llm.name ?? "—"}</strong>
                {meta?.modes.llm.model ? ` · ${meta.modes.llm.model}` : ""}
              </p>
              <p className="mt-1">
                {available.includes("hi")
                  ? "Hindi and Hinglish are available because a remote speech key is configured."
                  : "Hindi and Hinglish need SARVAM_API_KEY. Without it, speech input is off."}
              </p>
            </div>
            <VoiceLockSettings
              enabled={me.user.voice_verification_enabled}
              available={meta ? (meta.voice_verification?.available ?? false) : null}
            />
          </section>

          <section id="account" className="crm-card scroll-mt-24 p-5">
            <h2 className="text-[13px] font-semibold text-crm-text">Account</h2>
            <p className="mt-2 text-sm text-muted">{me.user.email}</p>
            <p className="mt-2 text-xs leading-relaxed text-muted">
              Account deletion is handled by support so invoices and ledgers are not lost by
              accident. Sign out below when you are done.
            </p>
            <button
              type="button"
              onClick={() => void logout()}
              className="mt-4 h-12 rounded-2xl border border-line bg-white px-5 text-sm font-medium transition hover:border-ink"
            >
              Sign out
            </button>
          </section>

          {error ? <ErrorNote>{error}</ErrorNote> : null}
          {notice ? (
            <p className="rounded-2xl border border-teal/20 bg-teal-soft px-4 py-3 text-sm text-teal">
              {notice}
            </p>
          ) : null}

          <div className="flex flex-wrap items-center gap-3">
            <button
              type="submit"
              disabled={busy}
              className="h-9 rounded-md bg-vermillion px-4 text-[12px] font-semibold text-white transition hover:bg-vermillion-dark disabled:opacity-60"
            >
              {busy ? "Saving…" : "Save settings"}
            </button>
            <Link
              href="/voice"
              className="inline-flex h-9 items-center rounded-md border border-crm-line bg-white px-4 text-[12px] font-medium text-crm-text transition hover:bg-crm-hover"
            >
              Try the voice screen →
            </Link>
          </div>
          <p className="text-xs text-muted">
            {t(
              "Saved answers are used on the next turn; no restart is needed.",
              "सेव की गई जानकारी अगले काम में लगेगी; रीस्टार्ट की ज़रूरत नहीं।",
            )}
          </p>
          </form>
        </div>
      </div>
    </main>
  );
}
