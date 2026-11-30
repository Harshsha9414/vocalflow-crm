import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "Vocalflow — speak your books",
  description:
    "A voice-first CRM for Indian small businesses. Add customers, stock and bills by speaking.",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body className="min-h-dvh bg-paper text-ink antialiased">{children}</body>
    </html>
  );
}
