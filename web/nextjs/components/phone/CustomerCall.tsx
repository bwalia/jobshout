"use client";

import { useEffect, useState } from "react";
import axios from "axios";
import { useQuery } from "@tanstack/react-query";
import { Phone } from "lucide-react";
import { buttonPrimary, buttonSecondary, Field, inputClass } from "@/components/receptionist/ui";
import { getLinkedBusiness } from "@/lib/api/phone";
import { phone } from "@/lib/phone/client";
import { usePhone } from "@/lib/phone/store";
import { cn } from "@/lib/utils/cn";
import { CallCard } from "./PhoneDock";

/** What a customer sees on a business's link: no account, one button. */
export function CustomerCall({ link }: { link: string }) {
  const business = useQuery({ queryKey: ["call-link", link], queryFn: () => getLinkedBusiness(link), retry: false });
  const { call, note } = usePhone();
  const [name, setName] = useState("");
  useEffect(() => () => phone.stop(), []);
  const gone = axios.isAxiosError(business.error) && business.error.response?.status === 404;
  return (
    <main className="flex min-h-screen items-center justify-center bg-background px-4 py-10 text-foreground">
      <div className="w-full max-w-sm space-y-4">
        {business.isPending && <p role="status" className="text-center text-sm text-muted-foreground">Loading…</p>}
        {business.isError && (
          <div className="space-y-3 text-center">
            <h1 className="text-xl font-semibold">{gone ? "This link is not working" : "Something went wrong"}</h1>
            <p className="text-sm text-muted-foreground">{gone ? "Please ask the business for a new one." : "Check your connection and try again."}</p>
            {!gone && <button type="button" className={buttonSecondary} onClick={() => void business.refetch()}>Try again</button>}
          </div>
        )}
        {business.data && (
          <>
            <div className="text-center">
              <h1 className="text-2xl font-semibold">{business.data.name}</h1>
              <p className="mt-1 text-sm text-muted-foreground">Call us from your browser.</p>
            </div>
            {(call || note) && <CallCard />}
            {!call && (
              <form className="space-y-4 rounded-xl border border-border bg-card p-5"
                onSubmit={(e) => { e.preventDefault(); void phone.callAsGuest(link, name.trim(), business.data.name); }}>
                <Field label="Your name">
                  <input required maxLength={60} autoComplete="name" className={cn(inputClass, "w-full")} value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <button type="submit" className={cn(buttonPrimary, "w-full justify-center py-2.5")} disabled={!name.trim()}>
                  <Phone className="h-4 w-4" aria-hidden /> Call
                </button>
                <p className="text-xs text-muted-foreground">
                  An AI receptionist answers. You can ask it for a person. Your browser will ask to use your microphone.
                  Your voice is not recorded, but what you say to the AI is written down for {business.data.name}.
                </p>
              </form>
            )}
          </>
        )}
      </div>
    </main>
  );
}
