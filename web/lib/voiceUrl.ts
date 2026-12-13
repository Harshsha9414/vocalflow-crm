/** Add the supported spoken language to a voice socket URL. */
export function withVoiceLanguage(url: string, language?: string): string {
  if (language !== "en" && language !== "hi" && language !== "hinglish") {
    return url;
  }
  const parsed = new URL(url);
  parsed.searchParams.set("language", language);
  return parsed.toString();
}
