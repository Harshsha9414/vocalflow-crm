"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  ApiError,
  getMe,
  type Meta,
  type OnboardingAnswer,
  type Step as ApiStep,
} from "@/lib/api";
import { INDUSTRIES, industryLabel, normalizeUpi } from "@/lib/copy";
import { languageLabel, normalizeLang, translator, type Lang } from "@/lib/i18n";
import { useDictation } from "@/lib/useDictation";
import { ErrorNote, Field, Wordmark } from "@/components/ui";

type Step = Exclude<ApiStep, "done">;
type Phase = "idle" | "listening" | "understanding" | "review" | "editing" | "saving";

type Review = {
  step: Step;
  transcript: string;
  answer: OnboardingAnswer;
  edited?: string;
  saveError?: string;
};

const STEP_ORDER: Step[] = ["language", "company_name", "industry", "upi"];

function questionFor(step: Step, lang: Lang): { title: string; help: string } {
  const t = translator(lang);
  switch (step) {
    case "language":
      return {
        title: "Choose your language",
        help: t(
          "Tap a language, or speak it. You can change this later.",
          "भाषा चुनिए या बोलिए। बाद में बदल सकते हैं।",
        ),
      };
    case "company_name":
      return {
        title: t("What is your business called?", "आपके धंधे का नाम क्या है?"),
        help: t(
          "Say the name exactly as you want it on the bill. We will show it for confirmation.",
          "दुकान का नाम वैसे बोलिए जैसे बिल पर चाहिए। हम पहले दिखाएँगे।",
        ),
      };
    case "industry":
      return {
        title: t("What does your business sell?", "आपका धंधा क्या बेचता है?"),
        help: t(
          "Say a category, or type it. You can also pick one from the list.",
          "श्रेणी बोलिए या लिखिए। सूची से चुन भी सकते हैं।",
        ),
      };
    case "upi":
      return {
        title: t("What is your UPI ID?", "आपकी UPI ID क्या है?"),
        help: t(
          "Say it like “sharma at okaxis”, or type it. You can skip this for now.",
          "“sharma at okaxis” जैसे बोलिए या लिखिए। अभी छोड़ भी सकते हैं।",
        ),
      };
  }
}

function stepLabel(step: Step, t: (en: string, hi: string) => string): string {
  switch (step) {
    case "language":
      return t("Language", "भाषा");
    case "company_name":
      return t("Business name", "धंधे का नाम");
    case "industry":
      return t("Industry", "श्रेणी");
    case "upi":
      return t("UPI ID", "UPI ID");
  }
}

function displayValue(step: Step, value: string, lang: Lang): string {
  switch (step) {
    case "industry":
      return industryLabel(value, lang === "hi" ? "hi" : "en") || value;
    case "language":
      return languageLabel(value as Lang);
    default:
      return value;
  }
}

function patchFor(step: Step, value: string): Record<string, unknown> | null {
  switch (step) {
    case "language":
      return { ui_language: value, voice_language: value };
    case "company_name":
      return { name: value };
    case "industry":
      return { industry: value };
    case "upi":
      return value === "__skip__"
        ? { upi_deferred: true }
        : { upi_id: value, upi_deferred: false };
    default:
      return null;
  }
}

function reasonCopy(reason: string | undefined, t: (en: string, hi: string) => string): string {
  switch (reason) {
    case "no_name":
      return t(
        "I couldn't find a business name in that. Say it again, or type it.",
        "उसमें धंधे का नाम नहीं मिला। फिर बोलिए या लिखिए।",
      );
    case "unknown_industry":
      return t(
        "I couldn't match that to a category. Choose one below.",
        "यह किसी श्रेणी में नहीं मिला। नीचे से चुनिए।",
      );
    case "invalid_upi":
      return t(
        "That doesn't look like a complete UPI ID. Say it again, or type it.",
        "यह पूरी UPI ID नहीं लगी। फिर बोलिए या लिखिए।",
      );
    case "unknown_language":
      return t(
        "Please choose English, Hindi or Hinglish.",
        "English, हिंदी या Hinglish चुनिए।",
      );
    case "empty_transcript":
      return t("I didn't hear anything. Try again.", "कुछ सुनाई नहीं दिया। फिर कोशिश कीजिए।");
    case "interpret_failed":
      return t(
        "I couldn't understand that answer. Type it, or try again.",
        "जवाब समझ नहीं आया। लिखिए या फिर कोशिश कीजिए।",
      );
    default:
      return t(
        "Check this answer before continuing.",
        "आगे बढ़ने से पहले जवाब देखिए।",
      );
  }
}

function skipLabel(step: Step, t: (en: string, hi: string) => string): string {
  return step === "upi"
    ? t("Skip UPI for now", "UPI अभी छोड़िए")
    : t("Skip this step", "यह चरण छोड़िए");
}

export default function OnboardingPage() {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [step, setStep] = useState<Step>("language");
  const [lang, setLang] = useState<Lang>("en");
  const [phase, setPhase] = useState<Phase>("idle");
  const [review, setReview] = useState<Review | null>(null);
  const [draft, setDraft] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [loaded, setLoaded] = useState(false);

  const mountedRef = useRef(true);
  const busyRef = useRef(false);
  const requestSeq = useRef(0);
  const stepRef = useRef<Step>(step);
  const langRef = useRef<Lang>(lang);
  const phaseRef = useRef<Phase>(phase);
  const reviewRef = useRef<Review | null>(review);
  stepRef.current = step;
  langRef.current = lang;
  phaseRef.current = phase;
  reviewRef.current = review;

  const t = useMemo(() => translator(lang), [lang]);
  const sttAvailable = meta?.modes?.stt?.available !== false;

  // The language step has no chosen language yet, so listen in codemix. UPI is
  // Latin text and must not be transcribed as Devanagari.
  const voiceLanguage = useMemo(() => {
    if (step === "language") return "hinglish";
    if (step === "upi") return "en";
    const available = meta?.modes?.stt?.languages ?? ["en"];
    const wanted = lang === "hinglish" ? "hinglish" : lang;
    return available.includes(wanted) ? wanted : "en";
  }, [step, lang, meta]);

  function enterPhase(next: Phase) {
    phaseRef.current = next;
    setPhase(next);
  }

  function enterStep(next: Step) {
    stepRef.current = next;
    setStep(next);
  }

  function enterLang(next: Lang) {
    langRef.current = next;
    setLang(next);
  }

  const load = useCallback(async () => {
    try {
      const [m, info] = await Promise.all([getMe(), api.meta().catch(() => null)]);
      if (!m) {
        window.location.replace("/login");
        return;
      }
      if (!m.onboarding.required) {
        window.location.replace("/app");
        return;
      }
      setMeta(info);
      setError(null);
      const next = (m.onboarding.step === "done" ? "language" : m.onboarding.step) as Step;
      const resolved = STEP_ORDER.includes(next) ? next : "language";
      enterStep(resolved);
      enterLang(normalizeLang(m.business?.ui_language));
      reviewRef.current = null;
      setReview(null);
      setDraft("");
      enterPhase("idle");
      setLoaded(true);
    } catch {
      setError("Could not load your account. Refresh the page.");
      setLoaded(true);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      requestSeq.current += 1;
    };
  }, []);

  const interpret = useCallback(
    async (text: string) => {
      const stepNow = stepRef.current;
      const seq = ++requestSeq.current;
      setError(null);
      enterPhase("understanding");
      try {
        const answer = await api.interpretOnboarding({
          step: stepNow,
          transcript: text,
          language: stepNow === "language" ? "hinglish" : langRef.current,
        });
        if (!mountedRef.current || seq !== requestSeq.current) return;
        const next: Review = { step: stepNow, transcript: text, answer };
        reviewRef.current = next;
        setReview(next);
        enterPhase("review");
      } catch (err) {
        if (!mountedRef.current || seq !== requestSeq.current) return;
        if (err instanceof ApiError && err.status === 409) {
          await load();
          return;
        }
        const fallbackValue = stepNow === "upi" ? normalizeUpi(text) : text.trim();
        const next: Review = {
          step: stepNow,
          transcript: text,
          answer: {
            value: fallbackValue,
            valid: false,
            confidence: 0,
            source: "fallback",
            reason: "interpret_failed",
          },
        };
        reviewRef.current = next;
        setReview(next);
        enterPhase("review");
      }
    },
    [load],
  );

  const transcriptRef = useRef<(text: string) => void>(() => {});
  transcriptRef.current = (text: string) => {
    if (phaseRef.current !== "listening") return;
    void interpret(text);
  };

  const onTranscript = useCallback((text: string) => transcriptRef.current(text), []);
  const onVoiceError = useCallback((message: string) => {
    if (!mountedRef.current) return;
    setError(message);
    enterPhase("idle");
  }, []);

  const dictation = useDictation({
    language: voiceLanguage,
    onTranscript,
    onError: onVoiceError,
  });

  useEffect(() => {
    if (dictation.state === "error" && phaseRef.current === "listening") {
      enterPhase("idle");
    }
  }, [dictation.state]);

  const startListening = useCallback(() => {
    if (busyRef.current || phaseRef.current === "saving" || phaseRef.current === "understanding") {
      return;
    }
    if (!sttAvailable) {
      setError("Voice input is unavailable. Type your answer instead.");
      setDraft("");
      enterPhase("editing");
      return;
    }
    requestSeq.current += 1;
    setError(null);
    reviewRef.current = null;
    setReview(null);
    enterPhase("listening");
    void dictation.start();
  }, [dictation, sttAvailable]);

  function stopListening() {
    dictation.pause();
    enterPhase("idle");
  }

  const save = useCallback(
    async (patch: Record<string, unknown>) => {
      busyRef.current = true;
      enterPhase("saving");
      setError(null);
      try {
        const updated = await api.patchBusiness(patch);
        if (!mountedRef.current) return;
        reviewRef.current = null;
        setReview(null);
        setDraft("");
        if (!updated.onboarding.required) {
          window.location.replace("/app");
          return;
        }
        const next = (updated.onboarding.step === "done" ? "upi" : updated.onboarding.step) as Step;
        enterStep(STEP_ORDER.includes(next) ? next : "upi");
        enterLang(normalizeLang(updated.business?.ui_language));
        enterPhase("idle");
      } catch (err) {
        if (!mountedRef.current) return;
        if (err instanceof ApiError && err.status === 409) {
          await load();
          return;
        }
        const message = err instanceof ApiError ? err.message : "Could not save that. Try again.";
        setError(message);
        const current = reviewRef.current;
        if (current) {
          const next = { ...current, saveError: message };
          reviewRef.current = next;
          setReview(next);
          enterPhase("review");
        } else {
          enterPhase("idle");
        }
      } finally {
        busyRef.current = false;
      }
    },
    [load],
  );

  const skip = useCallback(async () => {
    if (busyRef.current) return;
    requestSeq.current += 1;
    busyRef.current = true;
    enterPhase("saving");
    setError(null);
    try {
      const updated = await api.skipOnboardingStep(stepRef.current);
      if (!mountedRef.current) return;
      reviewRef.current = null;
      setReview(null);
      setDraft("");
      if (!updated.onboarding.required) {
        window.location.replace("/app");
        return;
      }
      const next = (updated.onboarding.step === "done" ? "upi" : updated.onboarding.step) as Step;
      enterStep(STEP_ORDER.includes(next) ? next : "upi");
      enterLang(normalizeLang(updated.business?.ui_language));
      enterPhase("idle");
    } catch (err) {
      if (!mountedRef.current) return;
      if (err instanceof ApiError && err.status === 409) {
        await load();
        return;
      }
      const message = err instanceof ApiError ? err.message : "Could not skip this step. Try again.";
      setError(message);
      const current = reviewRef.current;
      if (current) {
        const next = { ...current, saveError: message };
        reviewRef.current = next;
        setReview(next);
        enterPhase("review");
      } else {
        enterPhase("idle");
      }
    } finally {
      busyRef.current = false;
    }
  }, [load]);

  const confirm = useCallback(async () => {
    const current = reviewRef.current;
    if (!current || busyRef.current) return;
    if (!current.answer.valid) {
      beginEdit();
      return;
    }
    const value = current.edited ?? current.answer.value;
    const patch = patchFor(current.step, value);
    if (!patch) return;
    await save(patch);
  }, [save]);

  function beginEdit() {
    setError(null);
    if (stepRef.current === "language") {
      reviewRef.current = null;
      setReview(null);
      enterPhase("idle");
      return;
    }
    requestSeq.current += 1;
    const current = reviewRef.current;
    setDraft(current?.edited ?? current?.answer.value ?? "");
    enterPhase("editing");
  }

  function beginBlankEdit() {
    if (busyRef.current) return;
    requestSeq.current += 1;
    setError(null);
    setDraft("");
    enterPhase("editing");
  }

  function cancelEdit() {
    enterPhase(reviewRef.current ? "review" : "idle");
  }

  const submitEdit = useCallback(async () => {
    setError(null);
    const stepNow = stepRef.current;
    let value = draft.replace(/\s+/g, " ").trim();
    if (!value) {
      setError("Please enter an answer.");
      return;
    }
    if (stepNow === "industry") {
      if (!INDUSTRIES.some((industry) => industry.id === value)) {
        setError("Choose a category.");
        return;
      }
    } else if (stepNow === "upi") {
      const normalized = normalizeUpi(value);
      if (!normalized) {
        setError("That doesn't look like a UPI ID. Try again, or skip this step.");
        return;
      }
      value = normalized;
    } else if (stepNow === "company_name") {
      const count = Array.from(value).length;
      if (count < 2 || count > 120) {
        setError("Enter a business name (2-120 characters).");
        return;
      }
    }
    const patch = patchFor(stepNow, value);
    if (!patch) return;
    const next: Review = {
      step: stepNow,
      transcript: reviewRef.current?.transcript ?? "",
      answer: { value, valid: true, confidence: 1, source: "fallback" },
      edited: value,
    };
    reviewRef.current = next;
    setReview(next);
    setError(null);
    await save(patch);
  }, [draft, save]);

  async function tapLanguage(choice: Lang) {
    if (busyRef.current || phaseRef.current === "understanding") return;
    requestSeq.current += 1;
    dictation.pause();
    enterLang(choice);
    await save({ ui_language: choice, voice_language: choice });
  }

  const status =
    phase === "saving"
      ? t("Saving…", "सेव हो रहा है…")
      : phase === "understanding"
        ? t("Understanding…", "समझ रहा हूँ…")
        : phase === "listening"
          ? dictation.state === "hearing"
            ? t("I'm hearing you…", "सुन रहा हूँ…")
            : dictation.state === "connecting"
              ? t("Connecting…", "जोड़ रहा हूँ…")
              : t("Listening…", "सुन रहा हूँ…")
          : phase === "review"
            ? t("Check the answer below.", "नीचे जवाब देखिए।")
            : step === "language"
              ? t("Tap a language, or speak it.", "भाषा चुनिए या बोलिए।")
              : t("Tap Speak answer, or type it.", "बोलकर या लिखकर बताइए।");

  const question = questionFor(step, lang);
  const stepIndex = STEP_ORDER.indexOf(step);
  const shownError = error ?? dictation.error;

  if (!loaded) {
    return (
      <main className="mx-auto flex min-h-dvh w-full max-w-xl flex-col px-6 py-8">
        <Wordmark />
        <p className="mt-10 text-sm text-muted">Loading your setup…</p>
      </main>
    );
  }

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-xl flex-col px-6 py-8">
      <Wordmark />

      {step !== "language" ? (
        <>
          <div className="mt-8 flex items-center gap-2" aria-hidden>
            {STEP_ORDER.filter((s) => s !== "language").map((s, i) => (
              <span
                key={s}
                className={`h-1.5 flex-1 rounded-full ${i <= Math.max(0, stepIndex - 1) ? "bg-vermillion" : "bg-line"}`}
              />
            ))}
          </div>
          <p className="mt-3 text-xs uppercase tracking-[0.18em] text-muted">
            Setup · {Math.min(Math.max(1, stepIndex), 3)} of 3
          </p>
        </>
      ) : null}

      <section className={step === "language" ? "mt-12" : "mt-8"}>
        {step === "language" ? (
          <>
            <h1 className="text-3xl font-semibold leading-tight tracking-tight">अपनी भाषा चुनिए</h1>
            <p className="mt-2 text-xl text-muted">Choose your language</p>
            <p className="mt-3 text-base leading-relaxed text-muted">{question.help}</p>
          </>
        ) : (
          <>
            <p className="text-sm text-muted">
              {t("Let's set up your shop.", "दुकान की जानकारी सेट करते हैं।")}
            </p>
            <h1 className="mt-2 text-3xl font-semibold leading-tight tracking-tight">{question.title}</h1>
            <p className="mt-3 text-base leading-relaxed text-muted">{question.help}</p>
          </>
        )}
      </section>

      {step === "language" ? (
        <section className="mt-8 grid gap-3" aria-label="Language">
          {([
            { id: "en" as Lang, label: "English", hint: "Continue in English" },
            { id: "hi" as Lang, label: "हिंदी", hint: "हिंदी में आगे बढ़ें" },
            { id: "hinglish" as Lang, label: "Hinglish", hint: "Hindi + English" },
          ]).map((choice) => (
            <button
              key={choice.id}
              onClick={() => void tapLanguage(choice.id)}
              disabled={busyRef.current || phase === "saving" || phase === "understanding"}
              className="flex min-h-16 w-full items-center justify-between rounded-2xl border-2 border-line bg-white px-5 text-left transition hover:border-vermillion disabled:opacity-50"
            >
              <span className="text-lg font-semibold">{choice.label}</span>
              <span className="text-sm text-muted">{choice.hint}</span>
            </button>
          ))}
        </section>
      ) : null}

      {step !== "language" && phase !== "editing" ? (
        <section className="mt-8 rounded-3xl border border-line bg-white p-5">
          <p className="text-xs uppercase tracking-[0.18em] text-muted">
            {t("Your answer", "आपका जवाब")}
          </p>
          <div className="mt-4 flex flex-col gap-3 sm:flex-row">
            <button
              onClick={startListening}
              disabled={!sttAvailable || busyRef.current || phase === "listening" || phase === "understanding" || phase === "saving"}
              className="flex min-h-14 flex-1 items-center justify-center gap-2 rounded-2xl bg-vermillion px-5 text-base font-semibold text-white transition hover:bg-vermillion-dark disabled:opacity-50"
            >
              <MicGlyph className="h-5 w-5" />
              {t("Speak answer", "बोलकर बताइए")}
            </button>
            <button
              onClick={beginBlankEdit}
              disabled={busyRef.current || phase === "listening" || phase === "understanding" || phase === "saving"}
              className="min-h-14 flex-1 rounded-2xl border border-line bg-white px-5 text-base font-semibold transition hover:border-ink disabled:opacity-50"
            >
              {t("Type answer", "लिखकर बताइए")}
            </button>
          </div>
          {!sttAvailable ? (
            <p className="mt-3 text-sm text-amber-800">
              {t(
                "Voice input is unavailable right now. Type your answer.",
                "आवाज़ अभी उपलब्ध नहीं है। लिखकर बताइए।",
              )}
            </p>
          ) : null}
          <p className="mt-3 text-sm text-muted" role="status" aria-live="polite">
            {status}
          </p>
          {phase === "listening" ? (
            <button
              onClick={stopListening}
              className="mt-3 h-11 w-full rounded-xl border border-line bg-white text-sm font-medium text-muted transition hover:border-ink hover:text-ink"
            >
              {t("Stop listening", "सुनना रोकिए")}
            </button>
          ) : null}
          <button
            onClick={() => void skip()}
            disabled={busyRef.current || phase === "listening" || phase === "understanding" || phase === "saving"}
            className="mt-3 w-full text-center text-sm text-muted underline decoration-line underline-offset-4 transition hover:text-ink disabled:opacity-50"
          >
            {skipLabel(step, t)}
          </button>
        </section>
      ) : null}

      {step === "language" && phase !== "editing" ? (
        <section className="mt-4 rounded-3xl border border-line bg-white p-5">
          <div className="flex flex-col gap-3 sm:flex-row">
            <button
              onClick={startListening}
              disabled={!sttAvailable || busyRef.current || phase === "listening" || phase === "understanding" || phase === "saving"}
              className="flex min-h-14 flex-1 items-center justify-center gap-2 rounded-2xl border border-line bg-white px-5 text-base font-semibold transition hover:border-ink disabled:opacity-50"
            >
              <MicGlyph className="h-5 w-5" />
              {phase === "listening" ? t("Listening…", "सुन रहा हूँ…") : t("Speak answer", "बोलकर बताइए")}
            </button>
            {phase === "listening" ? (
              <button
                onClick={stopListening}
                className="min-h-14 rounded-2xl border border-line bg-white px-5 text-base font-medium text-muted transition hover:border-ink hover:text-ink"
              >
                {t("Stop", "रोकिए")}
              </button>
            ) : null}
          </div>
          <p className="mt-3 text-sm text-muted" role="status" aria-live="polite">
            {status}
          </p>
          <button
            onClick={() => void skip()}
            disabled={busyRef.current || phase === "listening" || phase === "understanding" || phase === "saving"}
            className="mt-3 w-full text-center text-sm text-muted underline decoration-line underline-offset-4 transition hover:text-ink disabled:opacity-50"
          >
            {skipLabel(step, t)}
          </button>
        </section>
      ) : null}

      {review && (phase === "review" || phase === "saving") ? (
        <section className="mt-6 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
          <p className="text-xs uppercase tracking-[0.18em] text-muted">
            {t("I heard", "मैंने सुना")}
          </p>
          <p className="mt-2 break-words text-base leading-relaxed text-muted">
            {review.transcript || "—"}
          </p>
          <p className="mt-4 text-xs uppercase tracking-[0.18em] text-muted">
            {stepLabel(review.step, t)}
          </p>
          <p className="mt-1 break-words text-2xl font-semibold">
            {displayValue(review.step, review.edited ?? review.answer.value, lang) || "—"}
          </p>
          {!review.answer.valid ? (
            <p className="mt-2 text-sm text-amber-800">{reasonCopy(review.answer.reason, t)}</p>
          ) : null}
          {review.saveError ? (
            <p className="mt-2 text-sm text-vermillion-dark" role="alert">
              {review.saveError}
            </p>
          ) : null}
          <div className="mt-5 grid gap-3 sm:grid-cols-3">
            {review.answer.valid ? (
              <button
                onClick={() => void confirm()}
                disabled={busyRef.current || phase === "saving"}
                className="h-14 rounded-2xl bg-ink text-base font-semibold text-white transition hover:bg-black disabled:opacity-50"
              >
                {phase === "saving" ? t("Saving…", "सेव हो रहा है…") : t("Confirm", "सही है")}
              </button>
            ) : null}
            <button
              onClick={startListening}
              disabled={!sttAvailable || busyRef.current || phase === "saving"}
              className="h-14 rounded-2xl border border-line bg-white text-base font-semibold transition hover:border-ink disabled:opacity-50"
            >
              {t("Say again", "फिर बोलिए")}
            </button>
            <button
              onClick={beginEdit}
              disabled={busyRef.current || phase === "saving"}
              className="h-14 rounded-2xl border border-line bg-white text-base font-semibold transition hover:border-ink disabled:opacity-50"
            >
              {t("Edit", "बदलिए")}
            </button>
          </div>
          <button
            onClick={() => void skip()}
            disabled={busyRef.current || phase === "saving"}
            className="mt-3 h-12 w-full rounded-2xl border border-line bg-white text-sm font-medium text-muted transition hover:border-ink hover:text-ink disabled:opacity-50"
          >
            {skipLabel(review.step, t)}
          </button>
        </section>
      ) : null}

      {phase === "editing" ? (
        <section className="mt-6 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
          <p className="text-xs uppercase tracking-[0.18em] text-muted">
            {t("Edit your answer", "अपना जवाब बदलिए")}
          </p>
          {step === "industry" ? (
            <label className="mt-4 block">
              <span className="mb-2 block text-base font-medium">{stepLabel(step, t)}</span>
              <select
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                autoFocus
                className="h-14 w-full rounded-2xl border border-line bg-white px-4 text-lg outline-none transition focus:border-ink"
              >
                <option value="">{t("Choose a category", "श्रेणी चुनिए")}</option>
                {INDUSTRIES.map((industry) => (
                  <option key={industry.id} value={industry.id}>
                    {lang === "hi" ? industry.hi : industry.en}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <div className="mt-4">
              <Field
                label={stepLabel(step, t)}
                name={step}
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                autoFocus
                autoCapitalize="none"
                autoCorrect="off"
                spellCheck={false}
                maxLength={step === "company_name" ? 120 : undefined}
                placeholder={
                  step === "company_name"
                    ? "Sharma Hardware"
                    : "sharma@okaxis"
                }
              />
            </div>
          )}
          <div className="mt-4 grid gap-3 sm:grid-cols-2">
            <button
              onClick={() => void submitEdit()}
              disabled={busyRef.current}
              className="h-14 rounded-2xl bg-ink text-base font-semibold text-white transition hover:bg-black disabled:opacity-50"
            >
              {t("Save and continue", "सेव करें")}
            </button>
            <button
              onClick={cancelEdit}
              disabled={busyRef.current}
              className="h-14 rounded-2xl border border-line bg-white text-base font-semibold transition hover:border-ink disabled:opacity-50"
            >
              {t("Cancel", "रद्द कीजिए")}
            </button>
          </div>
          <button
            onClick={() => void skip()}
            disabled={busyRef.current}
            className="mt-3 w-full text-center text-sm text-muted underline decoration-line underline-offset-4 transition hover:text-ink disabled:opacity-50"
          >
            {skipLabel(step, t)}
          </button>
        </section>
      ) : null}

      {shownError ? (
        <div className="mt-5">
          <ErrorNote>{shownError}</ErrorNote>
        </div>
      ) : null}

      <p className="mt-auto pt-10 text-xs leading-relaxed text-muted">
        {t(
          "The assistant listens, shows what it understood on a card, and saves only after you confirm. Nothing is spoken aloud.",
          "सहायक सुनता है, जो समझा उसे कार्ड पर दिखाता है, और आपके पुष्टि करने पर ही सेव करता है। कुछ भी बोला नहीं जाता।",
        )}
      </p>
    </main>
  );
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
