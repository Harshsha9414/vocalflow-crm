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
