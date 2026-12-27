"use client";

import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Mic, PhoneOff } from "lucide-react";
import { apiErrorMessage } from "@/lib/api/client";
import { getTalkTicket } from "@/lib/api/receptionist";
import { receptionistKeys, useReceptionistStatus } from "@/lib/hooks/useReceptionist";
import { phone } from "@/lib/phone/client";
import { callReceptionist, MicError, type CallEnd, type PhoneCall } from "@/lib/receptionist/phone";
import type { Business } from "@/lib/types/receptionist";
import { buttonPrimary, buttonSecondary, Card, Tick } from "./ui";

const ENDED: Record<CallEnd, string> = {
  done: "The call has ended.",
  transfer: "A caller would now be put through to a person. Nobody is rung from here.",
  busy: "All lines are busy. Try again when another call has finished.",
  failed: "Something went wrong. A caller would now hear the recorded message.",
  dropped: "The connection was lost.",
};

/** Speak to the receptionist from the browser, as a caller would by phone. */
export function Talk({ b }: { b: Business }) {
  const status = useReceptionistStatus();
  const qc = useQueryClient();
  const [state, setState] = useState<"idle" | "calling" | "speaking" | "listening">("idle");
  const [note, setNote] = useState("");
  const [headphones, setHeadphones] = useState(false);
  const call = useRef<PhoneCall | null>(null);
  const abort = useRef<AbortController | null>(null);
  // Leaving the page hangs up and lets go of the microphone.
  useEffect(() => () => abort.current?.abort(), []);

  if (!status.data?.talk) return null;

  const finish = (text: string) => {
    call.current = null;
    setState("idle");
    setNote(text);
    void qc.invalidateQueries({ queryKey: receptionistKeys.all });
  };
  const start = async () => {
    const mine = new AbortController();
    abort.current = mine;
    setNote("");
    setState("calling");
    try {
      call.current = await callReceptionist(
        () => getTalkTicket(b.id),
        headphones,
        { speaking: (it) => setState(it ? "speaking" : "listening"), ended: (how, to) => {
          finish(to ? "You are being put through." : ENDED[how]);
          if (to) void phone.call({ id: to, name: "" }, true);
        } },
        mine.signal
      );
    } catch (e) {
      if (!mine.signal.aborted) finish(e instanceof MicError ? e.message : apiErrorMessage(e, "Could not start the call"));
    }
  };
  const hangUp = () => {
    abort.current?.abort();
    finish("You hung up.");
  };

  return (
    <Card title="Talk to your receptionist"
      hint="Speak and listen as a caller would, using this computer's microphone. It counts as a real call: it is in the history, and a message you leave is passed on. Your voice is not recorded."
      action={
        state === "idle" ? (
          <button type="button" className={buttonPrimary} disabled={!b.enabled} onClick={() => void start()}><Mic className="h-3.5 w-3.5" /> Start talking</button>
        ) : (
          <span className="flex gap-2">
            {state !== "calling" && <button type="button" className={buttonSecondary} onClick={() => call.current?.pressZero()}>Press 0</button>}
            <button type="button" className={buttonSecondary} onClick={hangUp}><PhoneOff className="h-3.5 w-3.5" /> Hang up</button>
          </span>
        )
      }>
      <p role="status" className="text-sm text-muted-foreground">
        {state === "calling" ? "Calling…" : state === "speaking" ? (headphones ? "The receptionist is speaking. You can interrupt." : "The receptionist is speaking. Wait for your turn.")
          : state === "listening" ? "Your turn: speak now." : note || (b.enabled ? "" : "Press Start answering first.")}
      </p>
      {state === "idle" && (
        <div className="mt-2">
          <Tick label="I am wearing headphones" hint="Lets you interrupt, as on a phone. Without them the receptionist would hear itself." checked={headphones} onChange={setHeadphones} />
        </div>
      )}
    </Card>
  );
}
