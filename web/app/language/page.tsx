"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

// The language choice now happens inside the voice-only onboarding flow.
export default function LanguagePage() {
  const router = useRouter();
  useEffect(() => {
    router.replace("/onboarding");
  }, [router]);
  return (
    <main className="mx-auto flex min-h-dvh max-w-md items-center px-6">
      <p className="text-sm text-muted">Opening voice setup…</p>
    </main>
  );
}
