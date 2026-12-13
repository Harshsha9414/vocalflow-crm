export type Lang = "en" | "hi" | "hinglish";

export function normalizeLang(value?: string | null): Lang {
  if (value === "hi") return "hi";
  if (value === "hinglish") return "hinglish";
  return "en";
}

/** Pick English unless the user explicitly chose Hindi. Hinglish uses English copy. */
export function translator(lang: Lang) {
  return (en: string, hi: string) => (lang === "hi" ? hi : en);
}

export function languageLabel(lang: Lang): string {
  if (lang === "hi") return "हिंदी";
  if (lang === "hinglish") return "Hinglish";
  return "English";
}

export function speechLang(lang: Lang): string {
  if (lang === "hi") return "hi-IN";
  return "en-IN";
}

/**
 * Browser speech synthesis is deliberately opt-in (settings). It is not used
 * for money confirmation; the screen is always the source of truth.
 */
export function speak(text: string, lang: Lang, enabled: boolean) {
  if (!enabled || typeof window === "undefined" || !("speechSynthesis" in window)) return;
  const clean = text.replace(/[₹*_#]/g, " ").replace(/\s+/g, " ").trim();
  if (!clean) return;
  try {
    window.speechSynthesis.cancel();
    const utterance = new SpeechSynthesisUtterance(clean);
    utterance.lang = speechLang(lang);
    utterance.rate = 0.95;
    utterance.pitch = 1;
    window.speechSynthesis.speak(utterance);
  } catch {
    /* TTS is a convenience; never break the turn because of it */
  }
}

/**
 * Same browser voice as speak(), but resolves when the utterance ends so the
 * onboarding flow can wait for the question before opening the microphone.
 * A watchdog prevents a wedged SpeechSynthesis queue from blocking the flow.
 */
export function speakAsync(text: string, lang: Lang, enabled = true): Promise<void> {
  return new Promise((resolve) => {
    if (!enabled || typeof window === "undefined" || !("speechSynthesis" in window)) {
      resolve();
      return;
    }
    const clean = text.replace(/[₹*_#]/g, " ").replace(/\s+/g, " ").trim();
    if (!clean) {
      resolve();
      return;
    }
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      resolve();
    };
    try {
      window.speechSynthesis.cancel();
      const utterance = new SpeechSynthesisUtterance(clean);
      utterance.lang = speechLang(lang);
      utterance.rate = 0.95;
      utterance.pitch = 1;
      utterance.onend = finish;
      utterance.onerror = finish;
      window.speechSynthesis.speak(utterance);
      window.setTimeout(finish, Math.min(15000, Math.max(3000, clean.length * 110)));
    } catch {
      finish();
    }
  });
}
