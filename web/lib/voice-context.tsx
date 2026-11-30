"use client";

import { createContext, useContext, useEffect, useMemo, useState } from "react";

export type VoicePageContext = {
  page: string;
  customerId?: string;
  customerName?: string;
  invoiceId?: string;
  itemId?: string;
  itemName?: string;
};

type Store = {
  context: VoicePageContext;
  setContext: (context: VoicePageContext) => void;
};

const VoiceContext = createContext<Store | null>(null);

export function VoiceContextProvider({ children }: { children: React.ReactNode }) {
  const [context, setContext] = useState<VoicePageContext>({ page: "workspace" });
  const value = useMemo(() => ({ context, setContext }), [context]);
  return <VoiceContext.Provider value={value}>{children}</VoiceContext.Provider>;
}

export function useVoicePageContext(context: VoicePageContext) {
  const store = useContext(VoiceContext);
  const setContext = store?.setContext;
  useEffect(() => {
    setContext?.(context);
    return () => setContext?.({ page: "workspace" });
  }, [context.customerId, context.customerName, context.invoiceId, context.itemId, context.itemName, context.page, setContext]);
}

export function useVoiceContextStore(): Store {
  const store = useContext(VoiceContext);
  if (!store) {
    return { context: { page: "workspace" }, setContext: () => {} };
  }
  return store;
}
