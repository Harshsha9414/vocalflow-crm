import type { Config } from "tailwindcss";

const config: Config = {
  content: ["./app/**/*.{ts,tsx}", "./components/**/*.{ts,tsx}", "./lib/**/*.{ts,tsx}"],
  theme: {
    extend: {
      colors: {
        paper: "#FBF8F2",
        ink: "#16130E",
        muted: "#6B6358",
        line: "#E5DDD0",
        vermillion: "#D8421C",
        "vermillion-dark": "#B3330F",
        teal: "#0F5F52",
        "teal-soft": "#E8F1EE",
        // CRM shell — Twenty-inspired neutral surfaces.
        "crm-bg": "#F7F7F8",
        "crm-panel": "#FFFFFF",
        "crm-line": "#E6E6E8",
        "crm-text": "#131316",
        "crm-muted": "#6E6E76",
        "crm-hover": "#F4F4F5",
        "crm-sidebar": "#FBFBFC",
        "crm-active": "#EFEFF1",
      },
      fontFamily: {
        sans: [
          "Inter",
          "ui-sans-serif",
          "system-ui",
          "-apple-system",
          "Segoe UI",
          "sans-serif",
        ],
      },
      boxShadow: {
        card: "0 1px 0 0 #E5DDD0, 0 12px 32px -24px rgba(22,19,14,0.45)",
        crm: "0 1px 2px rgba(18,18,20,0.04), 0 8px 24px -20px rgba(18,18,20,0.25)",
      },
      borderRadius: {
        crm: "10px",
      },
    },
  },
  plugins: [],
};

export default config;
