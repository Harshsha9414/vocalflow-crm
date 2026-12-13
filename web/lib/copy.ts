export const CONSENT_VERSION = "2026-11-29";

export const INDUSTRIES = [
  { id: "kirana", hi: "किराना", en: "Grocery", keywords: ["grocery", "kirana", "general store", "provisions", "ration", "किराना", "दुकान"] },
  { id: "hardware", hi: "हार्डवेयर", en: "Hardware", keywords: ["hardware", "tools", "paint", "cement", "हार्डवेयर", "औजार"] },
  { id: "sanitary", hi: "सैनिटरी", en: "Sanitary", keywords: ["sanitary", "bathroom", "plumbing", "pipe", "सैनिटरी", "नल"] },
  { id: "garments", hi: "कपड़ा", en: "Garments", keywords: ["garment", "clothes", "cloth", "fabric", "saree", "कपड़ा", "कपड़े"] },
  { id: "electronics", hi: "इलेक्ट्रॉनिक्स", en: "Electronics", keywords: ["electronic", "tv", "appliance", "electric", "इलेक्ट्रॉनिक्स"] },
  { id: "mobile", hi: "मोबाइल", en: "Mobile", keywords: ["mobile", "phone", "sim", "accessory", "मोबाइल", "फोन"] },
  { id: "medical", hi: "मेडिकल", en: "Medical", keywords: ["medical", "pharmacy", "medicine", "chemist", "मेडिकल", "दवा"] },
  { id: "auto_parts", hi: "ऑटो पार्ट्स", en: "Auto parts", keywords: ["auto", "car", "bike", "spare", "parts", "गाड़ी", "ऑटो"] },
  { id: "building_material", hi: "बिल्डिंग मटेरियल", en: "Building material", keywords: ["building", "material", "brick", "sand", "steel", "बिल्डिंग", "ईंट"] },
  { id: "stationery", hi: "स्टेशनरी", en: "Stationery", keywords: ["stationery", "book", "pen", "copy", "स्टेशनरी", "किताब"] },
  { id: "cosmetics", hi: "कॉस्मेटिक", en: "Cosmetics", keywords: ["cosmetic", "beauty", "makeup", "cream", "कॉस्मेटिक", "सौंदर्य"] },
  { id: "food_supply", hi: "खाने-पीने का सामान", en: "Food supply", keywords: ["food", "snack", "restaurant", "catering", "खाना", "खाने"] },
  { id: "other", hi: "कुछ और", en: "Something else", keywords: ["other", "something else", "different", "कुछ और"] },
] as const;

export type IndustryId = (typeof INDUSTRIES)[number]["id"];

export function industryLabel(id: string | undefined, lang: "en" | "hi" = "en"): string {
  if (!id) return "";
  const found = INDUSTRIES.find((i) => i.id === id);
  if (!found) return id;
  return lang === "hi" ? found.hi : found.en;
}

/**
 * Maps a spoken industry phrase to a stable id. It is intentionally
 * deterministic: the onboarding flow asks a second question when it is unsure
 * rather than guessing.
 */
export function mapIndustry(text: string): IndustryId | null {
  const t = text.toLowerCase();
  let best: { id: IndustryId; score: number } | null = null;
  for (const industry of INDUSTRIES) {
    for (const keyword of industry.keywords) {
      if (t.includes(keyword.toLowerCase())) {
        const score = keyword.length;
        if (!best || score > best.score) best = { id: industry.id, score };
      }
    }
  }
  return best?.id ?? null;
}

/**
 * Spoken UPI IDs arrive as "sharma at okaxis", "sharma dot one at okhdfcbank",
 * or even "s h a r m a at o k a x i s". This is a conservative normaliser: it
 * returns "" whenever it cannot produce a valid VPA, so onboarding asks again
 * instead of saving a guessed handle. The owner always hears the readback.
 */
export function normalizeUpi(text: string): string {
  let s = text.toLowerCase().trim();
  if (!s) return "";

  // Strip the ways people preface the actual ID.
  s = s.replace(/^(?:my\s+)?upi(?:\s+id)?(?:\s+is)?\s+/i, "");
  s = s.replace(/^(?:mera|meri)\s+upi(?:\s+id)?\s+/i, "");
  s = s.replace(/^(?:it|this)\s+is\s+/i, "");

  // Spoken punctuation. "add"/"et" are common STT mishearings of "at".
  s = s.replace(/\s+(?:at\s+the\s+rate(?:\s+of)?|at\s+rate|at|add|et|एट)\s+/g, "@");
  s = s.replace(/\s+(?:dot|point|डॉट)\s+/g, ".");
  s = s.replace(/\s+(?:underscore|under\s+score|अंडरस्कोर)\s+/g, "_");
  s = s.replace(/\s+(?:dash|hyphen|डैश)\s+/g, "-");
  s = s.replace(/\s+/g, " ").trim();

  const at = s.indexOf("@");
  if (at < 0) return "";

  let local = s.slice(0, at).replace(/\s+/g, "");
  let domain = s.slice(at + 1).trim();
  domain = domain.split("@")[0];
  // Drop common trailing filler only when it is a separate word. "okaxis"
  // must never lose its final "is".
  domain = domain.replace(/\s+(?:please|thanks|thankyou|thankyouverymuch|haan|hai|is)\s*$/i, "");
  domain = domain.replace(/\s+/g, "");

  local = local.replace(/[^a-z0-9._-]/g, "").replace(/^[._-]+|[._-]+$/g, "");
  domain = domain.replace(/[^a-z0-9._-]/g, "").replace(/^[._-]+|[._-]+$/g, "");
  if (!local || !domain) return "";

  const upi = local + "@" + domain;
  if (!/^[a-z0-9](?:[a-z0-9._-]{1,255})@[a-z]{2,}$/.test(upi)) return "";
  return upi;
}

/** Render a saved VPA for a spoken confirmation. */
export function spokenUpi(upi: string): string {
  return upi.replace("@", " at ");
}

export function titleName(text: string): string {
  return text
    .trim()
    .replace(/\s+/g, " ")
    .split(" ")
    .map((w) => (w ? w[0].toUpperCase() + w.slice(1).toLowerCase() : w))
    .join(" ");
}
