"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { api, ApiError, getMe, type Me, type Meta } from "@/lib/api";
import { INDUSTRIES, mapIndustry, normalizeUpi, titleName, type IndustryId } from "@/lib/copy";
import { normalizeLang, translator, type Lang } from "@/lib/i18n";
import { useDictation } from "@/lib/useDictation";
import { ErrorNote, Wordmark } from "@/components/ui";

type Step = "language" | "company_name" | "industry" | "upi";
type Pending = { step: Step; value: string; industry?: IndustryId | null };

const STEP_ORDER: Step[] = ["language", "company_name", "industry", "upi"];

function parseLanguage(text: string): Lang | null {
  const t = text.toLowerCase();
  if (t.includes("hinglish") || t.includes("mix")) return "hinglish";
  if (t.includes("hindi") || t.includes("हिंदी")) return "hi";
  if (t.includes("english") || t.includes("angrezi") || t.includes("अंग्रेज़ी")) return "en";
  return null;
}

export default function OnboardingPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [step, setStep] = useState<Step>("language");
  const [lang, setLang] = useState<Lang>("en");
  const [pending, setPending] = useState<Pending | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [started, setStarted] = useState(false);
  const savingRef = useRef(false);

  const t = useMemo(() => translator(lang), [lang]);

  const load = useCallback(async () => {
    try {
      const [m, info] = await Promise.all([getMe(), api.meta().catch(() => null)]);
      // Never let a slow initial /v1/me overwrite a step that save() just
      // completed. The save response is newer than this request.
      if (savingRef.current) return;
      if (!m) {
        window.location.replace("/login");
        return;
      }
      if (!m.onboarding.required) {
        window.location.replace("/app");
        return;
      }
      setMe(m);
      setMeta(info);
      setLang(normalizeLang(m.business?.ui_language));
      const next = (m.onboarding.step === "done" ? "language" : m.onboarding.step) as Step;
      setStep(STEP_ORDER.includes(next) ? next : "language");
    } catch {
      setError("Could not load your account. Refresh the page.");
    }
  }, [router]);

  useEffect(() => {
    void load();
  }, [load]);

  const voiceLanguage = useMemo(() => {
    const available = meta?.modes.stt.languages ?? ["en"];
    return available.includes(lang) ? lang : "en";
  }, [lang, meta]);

  const onTranscript = useCallback(
    (text: string) => {
      const clean = text.trim();
      if (!clean) {
        setError("I didn't hear anything. Try again.");
        return;
      }
      setError(null);
      if (step === "language") {
        const parsed = parseLanguage(clean);
        if (!parsed) {
          setPending({ step, value: clean });
          setError("I couldn't map that to a language. Choose one below or say it again.");
          return;
        }
        setPending({ step, value: parsed });
        return;
      }
      if (step === "company_name") {
        setPending({ step, value: titleName(clean) });
        return;
      }
      if (step === "industry") {
        setPending({ step, value: clean, industry: mapIndustry(clean) });
        return;
      }
      const upi = normalizeUpi(clean);
      if (clean.toLowerCase().includes("skip") || clean.toLowerCase().includes("later")) {
        setPending({ step, value: "__skip__" });
        return;
      }
      if (!upi.includes("@") || upi.length < 5) {
        setError("That UPI ID didn't sound complete. Say it again, or skip.");
        return;
      }
      setPending({ step, value: upi });
    },
    [step],
  );

  const available = meta?.modes.stt.languages ?? ["en"];

  const dictation = useDictation({
    language: voiceLanguage,
    onTranscript,
    onError: setError,
  });

  async function save(patch: Record<string, unknown>) {
    setBusy(true);
    setError(null);
    savingRef.current = true;
    try {
      const updated = await api.patchBusiness(patch);
      setMe(updated);
      setPending(null);
      setStarted(false);
      await dictation.pause();
      if (!updated.onboarding.required) {
        // A full navigation is deliberate: if the final PATCH is followed by
        // a slow/stale /v1/me request, a client-side replace can briefly show
        // onboarding step one again. Reloading /app makes the server the sole
        // source of truth. Refresh already works for the user; do that here.
        window.location.replace("/app");
        return;
      }
      const next = (updated.onboarding.step === "done" ? "upi" : updated.onboarding.step) as Step;
      setStep(STEP_ORDER.includes(next) ? next : "upi");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save that. Try again.");
    } finally {
      savingRef.current = false;
      setBusy(false);
    }
  }

  function confirm() {
    if (!pending || busy) return;
    if (pending.step === "language" && !["en", "hi", "hinglish"].includes(pending.value)) {
      setError("Choose English, Hindi or Hinglish below.");
      return;
    }
    if (pending.step === "language") {
      const chosen = pending.value as Lang;
      setLang(chosen);
      const available = meta?.modes.stt.languages ?? ["en"];
      void save({
        ui_language: chosen,
        voice_language: available.includes(chosen) ? chosen : "en",
      });
      return;
    }
    if (pending.step === "company_name") {
      if (pending.value.trim().length < 2) {
        setError("That name is too short. Say the business name again.");
        return;
      }
      void save({ name: pending.value });
      return;
    }
    if (pending.step === "industry") {
      if (!pending.industry) return;
      void save({ industry: pending.industry });
      return;
    }
    if (pending.value === "__skip__") {
      void save({ upi_deferred: true });
      return;
    }
    void save({ upi_id: pending.value, upi_deferred: false });
  }

  function retry() {
    setPending(null);
    setError(null);
    setStarted(true);
    if (dictation.state === "idle" || dictation.state === "ready") {
      void dictation.listenAgain();
    } else {
      void dictation.start();
    }
  }

  const stepIndex = STEP_ORDER.indexOf(step);
  const prompt = promptFor(step, lang);

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-xl flex-col px-6 py-8">
      <Wordmark />

      <div className="mt-8 flex items-center gap-2" aria-hidden>
        {STEP_ORDER.map((s, i) => (
          <span
            key={s}
            className={`h-1.5 flex-1 rounded-full ${i <= stepIndex ? "bg-vermillion" : "bg-line"}`}
          />
        ))}
      </div>
      <p className="mt-3 text-xs uppercase tracking-[0.18em] text-muted">
        Voice setup · {Math.min(stepIndex + 1, 4)} of 4
      </p>

      <section className="mt-8">
        <p className="text-sm text-muted">{t("Let's set up your shop by voice.", "दुकान की जानकारी आवाज़ से सेट करते हैं।")}</p>
        <h1 className="mt-2 text-3xl font-semibold leading-tight tracking-tight">
          {prompt.title}
        </h1>
        <p className="mt-3 text-base leading-relaxed text-muted">{prompt.help}</p>
      </section>

      {!started && !pending ? (
        <button
          onClick={() => {
            setStarted(true);
            void dictation.start();
          }}
          className="mt-10 flex h-40 w-full flex-col items-center justify-center gap-3 rounded-[2rem] bg-vermillion text-white transition hover:bg-vermillion-dark"
        >
          <MicGlyph className="h-12 w-12" />
          <span className="text-lg font-semibold">{t("Tap and answer", "टैप कीजिए और बोलिए")}</span>
          <span className="text-xs text-white/70">{t("One answer at a time", "एक बार में एक जवाब")}</span>
        </button>
      ) : null}

      {started && !pending ? (
        <div className="mt-8 rounded-3xl border border-line bg-white p-6">
          <div className="flex items-center gap-4">
            <button
              onClick={() => {
                if (dictation.state === "hearing" || dictation.state === "listening") {
                  void dictation.pause();
                } else if (dictation.state === "idle" || dictation.state === "ready") {
                  void dictation.listenAgain();
                } else {
                  void dictation.start();
                }
              }}
              aria-label={
                dictation.state === "hearing" || dictation.state === "listening"
                  ? "Turn the microphone off"
                  : "Turn the microphone on"
              }
              aria-pressed={dictation.state === "hearing" || dictation.state === "listening"}
              className={`relative flex h-16 w-16 shrink-0 items-center justify-center rounded-full text-white transition ${
                dictation.state === "hearing" || dictation.state === "listening"
                  ? "bg-vermillion"
                  : "bg-ink"
              }`}
            >
              {(dictation.state === "hearing" || dictation.state === "listening") && (
                <span className="absolute inset-0 animate-ping rounded-full bg-vermillion/30" />
              )}
              <MicGlyph className="relative h-7 w-7" />
            </button>
            <div className="min-w-0">
              <p className="text-lg font-semibold">
                {dictation.state === "hearing"
                  ? t("I'm listening…", "सुन रहा हूँ…")
                  : dictation.state === "thinking"
                    ? t("Checking what I heard…", "सुनकर जाँच रहा हूँ…")
                    : t("Speak now", "अब बोलिए")}
              </p>
              <p className="text-sm text-muted">{t("Speak naturally. You can correct me next.", "सहज बोलिए। अगले कदम में सुधार कर सकते हैं।")}</p>
            </div>
          </div>
          <div className="mt-5 flex h-3 items-end gap-1" aria-hidden>
            {Array.from({ length: 18 }).map((_, i) => (
              <span
                key={i}
                className="flex-1 rounded-full bg-vermillion/70 transition-all duration-100"
                style={{ height: `${Math.max(10, Math.round(dictation.level * 100 * (0.4 + (i % 5) * 0.15)))}%` }}
              />
            ))}
          </div>
          <button
            onClick={() => {
              if (dictation.state === "hearing" || dictation.state === "listening") {
                void dictation.pause();
              } else {
                void dictation.start();
              }
            }}
            className="mt-5 text-sm font-medium text-muted underline underline-offset-4"
          >
            {dictation.state === "hearing" || dictation.state === "listening"
              ? t("Stop the microphone", "माइक बंद कीजिए")
              : t("Start listening again", "फिर सुनना शुरू कीजिए")}
          </button>
        </div>
      ) : null}

      {pending ? (
        <section className="mt-8 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
          <p className="text-xs uppercase tracking-[0.18em] text-muted">
            {t("I heard", "मैंने सुना")}
          </p>
          <p className="mt-2 break-words text-3xl font-semibold">{displayPending(pending, lang)}</p>
          {pending.step === "industry" && !pending.industry ? (
            <p className="mt-2 text-sm text-amber-800">
              {t("I couldn't match that to a category. Pick one:", "यह किसी श्रेणी में नहीं मिला। चुनिए:")}
            </p>
          ) : null}
          {pending.step === "upi" && pending.value === "__skip__" ? (
            <p className="mt-2 text-sm text-muted">{t("UPI will be added later in Settings.", "UPI बाद में सेटिंग्स से जोड़ा जा सकता है।")}</p>
          ) : null}
          {pending.step === "language" && pending.value === "hi" && !available.includes("hi") ? (
            <p className="mt-2 rounded-xl bg-amber-50 px-3 py-2 text-xs leading-relaxed text-amber-900">
              Hindi text will switch now, but the local model only understands English speech. Add a
              valid Deepgram or Sarvam key to speak Hindi.
            </p>
          ) : null}

          {pending.step === "industry" && !pending.industry ? (
            <div className="mt-5 grid gap-2 sm:grid-cols-3">
              {INDUSTRIES.slice(0, 2).map((i) => (
                <button
                  key={i.id}
                  onClick={() => setPending({ ...pending, industry: i.id, value: i.en })}
                  className="h-14 rounded-2xl border border-line bg-white text-base font-semibold transition hover:border-ink"
                >
                  {lang === "hi" ? i.hi : i.en}
                </button>
              ))}
              <button
                onClick={() => setPending({ ...pending, industry: "other", value: lang === "hi" ? "कुछ और" : "Something else" })}
                className="h-14 rounded-2xl border border-line bg-white text-base font-semibold transition hover:border-ink"
              >
                {t("Something else", "कुछ और")}
              </button>
            </div>
          ) : null}

          <div className="mt-6 grid grid-cols-2 gap-3">
            <button
              onClick={confirm}
              disabled={
                busy ||
                (pending.step === "industry" && !pending.industry) ||
                (pending.step === "language" && !["en", "hi", "hinglish"].includes(pending.value))
              }
              className="h-14 rounded-2xl bg-ink text-lg font-semibold text-white transition hover:bg-black disabled:opacity-50"
            >
              {busy ? t("Saving…", "सेव हो रहा है…") : t("Yes, that's right", "हाँ, सही है")}
            </button>
            <button
              onClick={retry}
              disabled={busy}
              className="h-14 rounded-2xl border border-line bg-white text-lg font-semibold transition hover:border-ink disabled:opacity-50"
            >
              {t("Say it again", "फिर बोलिए")}
            </button>
          </div>

          {pending.step === "upi" && pending.value !== "__skip__" ? (
            <button
              onClick={() => void save({ upi_deferred: true })}
              disabled={busy}
              className="mt-3 h-12 w-full rounded-2xl border border-line bg-white text-sm font-medium text-muted transition hover:border-ink hover:text-ink"
            >
              {t("Skip UPI for now", "UPI अभी छोड़िए")}
            </button>
          ) : null}

          {pending.step === "language" ? (
            <div className="mt-4 grid grid-cols-3 gap-2">
              {(["en", "hi", "hinglish"] as Lang[]).map((choice) => (
                <button
                  key={choice}
                  onClick={() => {
                    setLang(choice);
                    setPending({ step: "language", value: choice });
                  }}
                  className="h-11 rounded-xl border border-line bg-white text-sm font-medium transition hover:border-ink"
                >
                  {choice === "en" ? "English" : choice === "hi" ? "हिंदी" : "Hinglish"}
                </button>
              ))}
            </div>
          ) : null}
        </section>
      ) : null}

      {error ? (
        <div className="mt-5">
          <ErrorNote>{error}</ErrorNote>
        </div>
      ) : null}

      <p className="mt-auto pt-10 text-xs leading-relaxed text-muted">
        {t(
          "This setup is voice-only. You can change every answer later in Settings.",
          "यह सेटअप पूरा आवाज़ से है। हर जवाब बाद में सेटिंग्स से बदल सकते हैं।",
        )}
      </p>
    </main>
  );
}

function displayPending(pending: Pending, lang: Lang): string {
  if (pending.step === "language") {
    if (pending.value === "en") return "English";
    if (pending.value === "hi") return "हिंदी";
    if (pending.value === "hinglish") return "Hinglish";
    return pending.value;
  }
  if (pending.step === "industry" && pending.industry) {
    const found = INDUSTRIES.find((i) => i.id === pending.industry);
    return found ? (lang === "hi" ? found.hi : found.en) : pending.value;
  }
  if (pending.step === "upi" && pending.value === "__skip__") return "—";
  return pending.value;
}

function promptFor(step: Step, lang: Lang): { title: string; help: string } {
  const t = translator(lang);
  switch (step) {
    case "language":
      return {
        title: t("Which language should I use?", "मैं कौन सी भाषा बोलूँ?"),
        help: t(
          "Say English, Hindi or Hinglish. English is the default.",
          "English, हिंदी या Hinglish बोलिए। डिफ़ॉल्ट English है।",
        ),
      };
    case "company_name":
      return {
        title: t("What is your business called?", "आपके धंधे का नाम क्या है?"),
        help: t(
          "Say the shop name exactly as you want it on the bill.",
          "दुकान का नाम वैसे बोलिए जैसे बिल पर चाहिए।",
        ),
      };
    case "industry":
      return {
        title: t("What does your business sell?", "आपका धंधा क्या बेचता है?"),
        help: t(
          "Say grocery, hardware, sanitary, garments, electronics, mobile, medical, auto parts, building material, stationery, cosmetics or food.",
          "किराना, हार्डवेयर, सैनिटरी, कपड़ा, इलेक्ट्रॉनिक्स, मोबाइल, मेडिकल, ऑटो पार्ट्स, बिल्डिंग मटेरियल, स्टेशनरी, कॉस्मेटिक या खाना बोलिए।",
        ),
      };
    default:
      return {
        title: t("What is your UPI ID?", "आपकी UPI ID क्या है?"),
        help: t(
          "Say it like “sharma at okaxis”. I will read it back for confirmation, or say skip.",
          "“sharma at okaxis” जैसे बोलिए। मैं दोहराकर पुष्टि करूँगा, या skip बोलिए।",
        ),
      };
  }
}

function MicGlyph({ className = "" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden>
      <rect x="9" y="3" width="6" height="11" rx="3" />
      <path d="M5 11a7 7 0 0 0 14 0" strokeLinecap="round" />
      <path d="M12 18v3" strokeLinecap="round" />
    </svg>
  );
}
