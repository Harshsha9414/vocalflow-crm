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
 * Spoken UPI IDs arrive as "sharma at okaxis" or "sharma dot one at okhdfcbank".
 * This is a conservative normaliser; the user still confirms the result.
 */
export function normalizeUpi(text: string): string {
  return text
    .toLowerCase()
    .replace(/\s+at\s+/g, "@")
    .replace(/\s+(dot|point)\s+/g, ".")
    .replace(/\s+underscore\s+/g, "_")
    .replace(/\s+dash\s+/g, "-")
    .replace(/\bokay\b/g, "ok")
    .replace(/\s+/g, "")
    .replace(/[^a-z0-9@._-]/g, "")
    .replace(/^[._-]+|[._-]+$/g, "");
}

export function titleName(text: string): string {
  return text
    .trim()
    .replace(/\s+/g, " ")
    .split(" ")
    .map((w) => (w ? w[0].toUpperCase() + w.slice(1).toLowerCase() : w))
    .join(" ");
}
