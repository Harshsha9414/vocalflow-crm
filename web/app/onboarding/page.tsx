"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { api, ApiError, getMe, type Me, type Meta } from "@/lib/api";
import {
  INDUSTRIES,
  industryLabel,
  mapIndustry,
  normalizeUpi,
  spokenUpi,
  titleName,
  type IndustryId,
} from "@/lib/copy";
import { normalizeLang, speakAsync, translator, type Lang } from "@/lib/i18n";
import { useDictation } from "@/lib/useDictation";
import { ErrorNote, Wordmark } from "@/components/ui";

type Step = "language" | "company_name" | "industry" | "upi";
type Pending = { step: Step; value: string; industry?: IndustryId | null; spoken?: string };
type Phase = "idle" | "asking" | "listening" | "confirming" | "saving";

const STEP_ORDER: Step[] = ["language", "company_name", "industry", "upi"];

function parseLanguage(text: string): Lang | null {
  const t = text.toLowerCase();
  if (t.includes("hinglish") || t.includes("mix")) return "hinglish";
  if (t.includes("hindi") || t.includes("हिंदी")) return "hi";
  if (t.includes("english") || t.includes("angrezi") || t.includes("अंग्रेज़ी")) return "en";
  return null;
}

function isYes(text: string): boolean {
  return /(^|\s)(yes|yeah|yep|yup|haan|han|haanji|hanji|theek|thik|sahi|correct|ok|okay|bilkul|agree)(\s|$)/i.test(text);
}

function isNo(text: string): boolean {
  return /(^|\s)(no|nahi|nahin|na|galat|wrong|change|badlo|badal|cancel)(\s|$)/i.test(text);
}

function isSkip(text: string): boolean {
  return /(^|\s)(skip|later|baad|baad me|baad mein)(\s|$)/i.test(text);
}

function companyNameFromSpeech(text: string): string {
  const patterns = [
    /^(?:my|mera|meri)\s+(?:company|business|shop|dukaan|firm)\s+(?:name|naam)\s+(?:is|hai)?\s+(.+)$/i,
    /^(?:my|mera|meri)\s+(?:company|business|shop|dukaan|firm)\s+(?:is|hai)\s+(.+)$/i,
    /^(?:company|business|shop|dukaan|firm)\s+(?:name|naam)\s+(?:is|hai)?\s+(.+)$/i,
    /^(?:the\s+)?name\s+is\s+(.+)$/i,
  ];
  for (const pattern of patterns) {
    const match = text.match(pattern);
    if (match) return titleName(match[1]);
  }
  return titleName(text);
}

function questionFor(step: Step, lang: Lang): string {
  if (step === "language") {
    return "Which language do you want to continue in? English, Hindi, or Hinglish.";
  }
  const p = promptFor(step, lang);
  return `${p.title} ${p.help}`;
}

function readbackFor(pending: Pending, lang: Lang): string {
  switch (pending.step) {
    case "language":
      return pending.value === "en" ? "English" : pending.value === "hi" ? "हिंदी" : "Hinglish";
    case "company_name":
      return pending.value;
    case "industry":
      return industryLabel(pending.industry ?? undefined, lang === "hi" ? "hi" : "en") || pending.value;
    case "upi":
      return pending.value === "__skip__" ? "skip UPI for now" : spokenUpi(pending.value);
  }
}

function confirmationFor(pending: Pending, lang: Lang): string {
  return `I heard ${readbackFor(pending, lang)}. Is that correct? Say yes, or say no to change.`;
}

function promptFor(step: Step, lang: Lang): { title: string; help: string } {
  const t = translator(lang);
  switch (step) {
    case "language":
      return {
        title: t("Which language should I use?", "मैं कौन सी भाषा बोलूँ?"),
        help: t(
          "Say English, Hindi or Hinglish. You can also tap a choice below.",
          "English, हिंदी या Hinglish बोलिए। नीचे से चुन भी सकते हैं।",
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
          "किराना, हार्डवेयर, सैनिटरी, कपड़ा, इलेक्ट्रॉनिक्स, मोबाइल, मेडिकल, ऑटो पार्ट्स, बिल्डिंग मटेरियल, स्टेशनरी, कॉसमेटिक या खाना बोलिए।",
        ),
      };
    default: // upi — the default is safe because every other case returns above.
      return {
        title: t("What is your UPI ID?", "आपकी UPI ID क्या है?"),
        help: t(
          "Say it like “sharma at okaxis”. Say the name, then “at”, then the bank handle. Or say skip.",
          "“sharma at okaxis” जैसे बोलिए। पहले नाम, फिर “at”, फिर बैंक हैंडल। या skip बोलिए।",
        ),
      };
  }
}

export default function OnboardingPage() {
  const router = useRouter();
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [step, setStep] = useState<Step>("language");
  const [lang, setLang] = useState<Lang>("en");
  const [pending, setPending] = useState<Pending | null>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const [assistantText, setAssistantText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [started, setStarted] = useState(false);
  const [loaded, setLoaded] = useState(false);

  const mountedRef = useRef(true);
  const savingRef = useRef(false);
  const busyRef = useRef(false);
  const startedRef = useRef(false);
  const seqRef = useRef(0);

  const stepRef = useRef<Step>(step);
  const langRef = useRef<Lang>(lang);
  const phaseRef = useRef<Phase>(phase);
  const pendingRef = useRef<Pending | null>(pending);
  stepRef.current = step;
  langRef.current = lang;
  phaseRef.current = phase;
  pendingRef.current = pending;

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
      setLoaded(true);
    } catch {
      setError("Could not load your account. Refresh the page.");
      setLoaded(true);
    }
  }, [router]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      seqRef.current += 1;
      window.speechSynthesis?.cancel();
    };
  }, []);

  const voiceLanguage = useMemo(() => {
    const available = meta?.modes.stt.languages ?? ["en"];
    return available.includes(lang) ? lang : "en";
  }, [lang, meta]);

  // UPI IDs are Latin text. Even after choosing Hindi, transcribe this one step
  // in English so the STT does not return Devanagari for a bank handle.
  const dictationLanguage = step === "upi" ? "en" : voiceLanguage;

  const handlerRef = useRef<(text: string) => void>(() => {});
  const onTranscript = useCallback((text: string) => {
    handlerRef.current(text);
  }, []);
  const onError = useCallback((message: string) => {
    if (!mountedRef.current) return;
    setError(message);
    setPhase("idle");
  }, []);

  const dictation = useDictation({
    language: dictationLanguage,
    onTranscript,
    onError,
  });

  async function sayAndListen(text: string, language: Lang, target: "listening" | "confirming") {
    const seq = ++seqRef.current;
    setAssistantText(text);
    setPhase("asking");
    dictation.pause();
    await speakAsync(text, language, true);
    if (!mountedRef.current || seq !== seqRef.current) return;
    phaseRef.current = target;
    setPhase(target);
    void dictation.start();
  }

  async function askStep(next: Step, language: Lang) {
    setPending(null);
    pendingRef.current = null;
    setStep(next);
    stepRef.current = next;
    await sayAndListen(questionFor(next, language), language, "listening");
  }

  async function begin() {
    if (startedRef.current) return;
    startedRef.current = true;
    setStarted(true);
    await askStep(stepRef.current, langRef.current);
  }

  async function chooseLanguage(choice: Lang) {
    if (busyRef.current) return;
    startedRef.current = true;
    setStarted(true);
    setLang(choice);
    langRef.current = choice;
    setPending(null);
    pendingRef.current = null;
    const next = await save({
      ui_language: choice,
      voice_language: availableLanguages.includes(choice) ? choice : "en",
    });
    if (next) await askStep(next, choice);
  }

  async function chooseIndustry(id: IndustryId) {
    const language = langRef.current;
    const value = industryLabel(id, language === "hi" ? "hi" : "en");
    const p: Pending = { step: "industry", value, industry: id };
    setPending(p);
    pendingRef.current = p;
    await sayAndListen(confirmationFor(p, language), language, "confirming");
  }

  async function confirmPending(p: Pending, language: Lang) {
    setPending(p);
    pendingRef.current = p;
    await sayAndListen(confirmationFor(p, language), language, "confirming");
  }

  async function handleTranscript(text: string) {
    if (!mountedRef.current) return;
    if (phaseRef.current === "saving") return;
    const clean = text.trim();
    const language = langRef.current;

    if (!clean) {
      const target = phaseRef.current === "confirming" ? "confirming" : "listening";
      const question = target === "confirming" && pendingRef.current
        ? confirmationFor(pendingRef.current, language)
        : questionFor(stepRef.current, language);
      await sayAndListen(`I didn't hear anything. ${question}`, language, target);
      return;
    }

    setError(null);

    if (phaseRef.current === "confirming" && pendingRef.current) {
      const p = pendingRef.current;
      if (isYes(clean)) {
        await commitPending();
        return;
      }
      if (isNo(clean)) {
        setPending(null);
        pendingRef.current = null;
        await sayAndListen(`Okay, let's try again. ${questionFor(p.step, language)}`, language, "listening");
        return;
      }
      await sayAndListen(`Please say yes or no. ${confirmationFor(p, language)}`, language, "confirming");
      return;
    }

    const stepNow = stepRef.current;

    if (stepNow === "language") {
      const parsed = parseLanguage(clean);
      if (!parsed) {
        await sayAndListen("Please say English, Hindi, or Hinglish.", language, "listening");
        return;
      }
      await confirmPending({ step: "language", value: parsed }, parsed);
      return;
    }

    if (stepNow === "company_name") {
      const name = companyNameFromSpeech(clean);
      if (name.length < 2) {
        await sayAndListen("That name is too short. Please say the business name again.", language, "listening");
        return;
      }
      await confirmPending({ step: "company_name", value: name }, language);
      return;
    }

    if (stepNow === "industry") {
      const matched = mapIndustry(clean);
      if (!matched) {
        const p: Pending = { step: "industry", value: titleName(clean), industry: null };
        setPending(p);
        pendingRef.current = p;
        await sayAndListen(
          "I couldn't match that to a category. Please say grocery, hardware, garments, electronics, medical, or tap one below.",
          language,
          "listening",
        );
        return;
      }
      await confirmPending({
        step: "industry",
        value: industryLabel(matched, language === "hi" ? "hi" : "en"),
        industry: matched,
      }, language);
      return;
    }

    // UPI
    if (isSkip(clean)) {
      await confirmPending({ step: "upi", value: "__skip__" }, language);
      return;
    }
    const upi = normalizeUpi(clean);
    if (!upi) {
      await sayAndListen(
        "I couldn't hear a complete UPI ID. Please say it in English letters, like sharma at okaxis. Say the name, then at, then the bank handle. You can also say skip.",
        language,
        "listening",
      );
      return;
    }
    await confirmPending({ step: "upi", value: upi, spoken: clean }, language);
  }
  handlerRef.current = (text) => {
    void handleTranscript(text);
  };

  function patchFor(p: Pending): Record<string, unknown> {
    switch (p.step) {
      case "language": {
        const choice = p.value as Lang;
        return {
          ui_language: choice,
          voice_language: availableLanguages.includes(choice) ? choice : "en",
        };
      }
      case "company_name":
        return { name: p.value };
      case "industry":
        return { industry: p.industry };
      case "upi":
        return p.value === "__skip__"
          ? { upi_deferred: true }
          : { upi_id: p.value, upi_deferred: false };
    }
  }

  async function save(patch: Record<string, unknown>): Promise<Step | null> {
    busyRef.current = true;
    setBusy(true);
    savingRef.current = true;
    setPhase("saving");
    setError(null);
    try {
      const updated = await api.patchBusiness(patch);
      setMe(updated);
      setPending(null);
      pendingRef.current = null;
      dictation.pause();
      if (!updated.onboarding.required) {
        setPhase("idle");
        await speakAsync("All set. Opening your shop.", langRef.current, true);
        window.location.replace("/app");
        return null;
      }
      const next = (updated.onboarding.step === "done" ? "upi" : updated.onboarding.step) as Step;
      const resolved = STEP_ORDER.includes(next) ? next : "upi";
      setStep(resolved);
      stepRef.current = resolved;
      return resolved;
    } catch (err) {
      const message = err instanceof ApiError ? err.message : "Could not save that. Try again.";
      setError(message);
      setPending(null);
      pendingRef.current = null;
      await sayAndListen(`${message} ${questionFor(stepRef.current, langRef.current)}`, langRef.current, "listening");
      return null;
    } finally {
      savingRef.current = false;
      busyRef.current = false;
      setBusy(false);
    }
  }

  async function commitPending() {
    const p = pendingRef.current;
    if (!p || busyRef.current) return;
    if (p.step === "industry" && !p.industry) {
      await sayAndListen("Please say or tap a category first.", langRef.current, "listening");
      return;
    }
    if (p.step === "language") {
      const chosen = p.value as Lang;
      setLang(chosen);
      langRef.current = chosen;
    }
    const next = await save(patchFor(p));
    if (next) await askStep(next, langRef.current);
  }

  async function retry() {
    const p = pendingRef.current;
    setPending(null);
    pendingRef.current = null;
    await sayAndListen(`Okay, let's try again. ${questionFor(p?.step ?? stepRef.current, langRef.current)}`, langRef.current, "listening");
  }

  function confirmTap() {
    void commitPending();
  }

  function retryTap() {
    void retry();
  }

  function toggleMic() {
    if (busyRef.current) return;
    if (dictation.state === "listening" || dictation.state === "hearing") {
      dictation.pause();
      setPhase("idle");
      return;
    }
    setPhase("listening");
    void dictation.start();
  }

  const availableLanguages = meta?.modes.stt.languages ?? ["en"];
  const stepIndex = STEP_ORDER.indexOf(step);
  const prompt = promptFor(step, lang);

  const status =
    busy || phase === "saving"
      ? "Saving…"
      : phase === "asking"
        ? "Assistant is asking…"
        : phase === "confirming"
          ? "Confirm what you heard…"
          : dictation.state === "hearing"
            ? "I'm hearing you…"
            : dictation.state === "thinking"
              ? "Checking what I heard…"
              : phase === "listening"
                ? "Listening… Say your answer."
                : "Tap the mic to speak.";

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
            Voice setup · {Math.min(Math.max(1, stepIndex), 3)} of 3
          </p>
        </>
      ) : null}

      <section className={step === "language" ? "mt-12" : "mt-8"}>
        {step === "language" ? (
          <>
            <h1 className="text-3xl font-semibold leading-tight tracking-tight">अपनी भाषा चुनिए</h1>
            <p className="mt-2 text-xl text-muted">Choose your language</p>
          </>
        ) : (
          <>
            <p className="text-sm text-muted">{t("Let's set up your shop by voice.", "दुकान की जानकारी आवाज़ से सेट करते हैं।")}</p>
            <h1 className="mt-2 text-3xl font-semibold leading-tight tracking-tight">{prompt.title}</h1>
            <p className="mt-3 text-base leading-relaxed text-muted">{prompt.help}</p>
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
              onClick={() => void chooseLanguage(choice.id)}
              disabled={busy}
              className="flex min-h-16 w-full items-center justify-between rounded-2xl border-2 border-line bg-white px-5 text-left transition hover:border-vermillion disabled:opacity-50"
            >
              <span className="text-lg font-semibold">{choice.label}</span>
              <span className="text-sm text-muted">{choice.hint}</span>
            </button>
          ))}
        </section>
      ) : null}

      {!started ? (
        <button
          onClick={() => void begin()}
          className="mt-8 flex h-36 w-full flex-col items-center justify-center gap-3 rounded-[2rem] bg-vermillion text-white transition hover:bg-vermillion-dark"
        >
          <MicGlyph className="h-10 w-10" />
          <span className="text-lg font-semibold">{t("Start the conversation", "बातचीत शुरू कीजिए")}</span>
          <span className="text-xs text-white/70">{t("The assistant will ask one question at a time", "सहायक एक-एक सवाल पूछेगा")}</span>
        </button>
      ) : (
        <section className="mt-8 rounded-3xl border border-line bg-white p-5">
          <p className="text-xs uppercase tracking-[0.18em] text-muted">{t("Assistant", "सहायक")}</p>
          <p className="mt-2 text-lg leading-relaxed">{assistantText || prompt.title}</p>
          <p className="mt-2 text-sm text-muted" role="status" aria-live="polite">{status}</p>
          <div className="mt-4 flex items-center gap-4">
            <button
              onClick={toggleMic}
              disabled={busy}
              aria-label={
                dictation.state === "listening" || dictation.state === "hearing"
                  ? "Turn the microphone off"
                  : "Turn the microphone on"
              }
              aria-pressed={dictation.state === "listening" || dictation.state === "hearing"}
              className={`relative flex h-14 w-14 shrink-0 items-center justify-center rounded-full text-white transition disabled:opacity-50 ${
                dictation.state === "listening" || dictation.state === "hearing"
                  ? "bg-vermillion"
                  : "bg-ink"
              }`}
            >
              {(dictation.state === "listening" || dictation.state === "hearing") && (
                <span className="absolute inset-0 animate-ping rounded-full bg-vermillion/30" />
              )}
              <MicGlyph className="relative h-6 w-6" />
            </button>
            <p className="text-sm text-muted">
              {dictation.state === "listening" || dictation.state === "hearing"
                ? t("Speak now. Tap to pause.", "अब बोलिए। रोकने के लिए टैप कीजिए।")
                : t("Tap the mic to answer again.", "फिर जवाब देने के लिए माइक दबाइए।")}
            </p>
          </div>
          {dictation.state === "listening" || dictation.state === "hearing" ? (
            <div className="mt-4 flex h-3 items-end gap-1" aria-hidden>
              {Array.from({ length: 18 }).map((_, i) => (
                <span
                  key={i}
                  className="flex-1 rounded-full bg-vermillion/70 transition-all duration-100"
                  style={{ height: `${Math.max(10, Math.round(dictation.level * 100 * (0.4 + (i % 5) * 0.15)))}%` }}
                />
              ))}
            </div>
          ) : null}
        </section>
      )}

      {pending ? (
        <section className="mt-6 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
          <p className="text-xs uppercase tracking-[0.18em] text-muted">{t("I heard", "मैंने सुना")}</p>
          <p className="mt-2 break-words text-2xl font-semibold">{readbackFor(pending, lang)}</p>
          {pending.step === "industry" && !pending.industry ? (
            <>
              <p className="mt-2 text-sm text-amber-800">
                {t("I couldn't match that to a category. Pick one:", "यह किसी श्रेणी में नहीं मिला। चुनिए:")}
              </p>
              <div className="mt-3 grid gap-2 sm:grid-cols-2">
                {INDUSTRIES.map((industry) => (
                  <button
                    key={industry.id}
                    onClick={() => void chooseIndustry(industry.id)}
                    disabled={busy}
                    className="min-h-12 rounded-xl border border-line bg-white px-3 text-sm font-medium transition hover:border-ink disabled:opacity-50"
                  >
                    {lang === "hi" ? industry.hi : industry.en}
                  </button>
                ))}
              </div>
            </>
          ) : (
            <div className="mt-5 grid grid-cols-2 gap-3">
              <button
                onClick={confirmTap}
                disabled={busy}
                className="h-14 rounded-2xl bg-ink text-lg font-semibold text-white transition hover:bg-black disabled:opacity-50"
              >
                {busy ? t("Saving…", "सेव हो रहा है…") : t("Yes, that's right", "हाँ, सही है")}
              </button>
              <button
                onClick={retryTap}
                disabled={busy}
                className="h-14 rounded-2xl border border-line bg-white text-lg font-semibold transition hover:border-ink disabled:opacity-50"
              >
                {t("Say it again", "फिर बोलिए")}
              </button>
            </div>
          )}
          {pending.step === "upi" && pending.value !== "__skip__" ? (
            <button
              onClick={() => {
                const p: Pending = { step: "upi", value: "__skip__" };
                setPending(p);
                pendingRef.current = p;
                void sayAndListen(confirmationFor(p, langRef.current), langRef.current, "confirming");
              }}
              disabled={busy}
              className="mt-3 h-12 w-full rounded-2xl border border-line bg-white text-sm font-medium text-muted transition hover:border-ink hover:text-ink disabled:opacity-50"
            >
              {t("Skip UPI for now", "UPI अभी छोड़िए")}
            </button>
          ) : null}
        </section>
      ) : null}

      {error ? (
        <div className="mt-5">
          <ErrorNote>{error}</ErrorNote>
        </div>
      ) : null}

      <p className="mt-auto pt-10 text-xs leading-relaxed text-muted">
        {step === "language"
          ? t(
              "The assistant asks one question at a time. It will read your answer back before saving.",
              "सहायक एक-एक सवाल पूछेगा और सेव करने से पहले आपका जवाब दोहराएगा।",
            )
          : t(
              "The assistant asks one question at a time and repeats your answer before saving. You can change every answer later in Settings.",
              "सहायक एक-एक सवाल पूछता है और सेव करने से पहले जवाब दोहराता है। हर जवाब बाद में सेटिंग्स से बदल सकते हैं।",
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
