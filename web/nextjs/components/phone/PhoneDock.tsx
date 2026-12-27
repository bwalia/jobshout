"use client";

import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Mic, MicOff, Phone, PhoneOff } from "lucide-react";
import { useBusinesses, useReceptionistStatus } from "@/lib/hooks/useReceptionist";
import { phone } from "@/lib/phone/client";
import { keepRingingHere } from "@/lib/phone/push";
import { setPhone, usePhone, type Phase } from "@/lib/phone/store";
import { useAuthStore } from "@/lib/store/auth-store";
import { cn } from "@/lib/utils/cn";

const PHASE: Record<Phase, string> = {
  calling: "Calling…",
  ringing: "Ringing…",
  incoming: "is calling you",
  connecting: "Connecting…",
  connected: "Connected",
  reconnecting: "Reconnecting…",
  "ai-connecting": "Connecting…",
  ai: "Connected",
};

function Clock({ since }: { since: number }) {
  const [now, setNow] = useState(since);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(t);
  }, []);
  const s = Math.max(0, Math.floor((now - since) / 1000));
  return <span className="tabular-nums">{`${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`}</span>;
}

const round =
  "inline-flex h-10 items-center gap-2 rounded-full px-4 text-sm font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2";

/** The AI that answers when a person does not: the first business it is on for. */
function PickAI() {
  const talk = useReceptionistStatus().data?.talk;
  const list = useBusinesses().data;
  const first = talk ? list?.find((b) => b.enabled) : undefined;
  const id = first?.id;
  const name = first?.name;
  useEffect(() => setPhone({ ai: id && name ? { id, name } : null }), [id, name]);
  return null;
}

/** The call going on and its buttons, or how the last one ended. */
export function CallCard({ className }: { className?: string }) {
  const { call, note } = usePhone();
  const incoming = call?.phase === "incoming";
  return (
    <section aria-label="Phone call" data-phase={call?.phase ?? "none"}
      className={cn("rounded-xl border border-border bg-card p-4", className)}>
      {call && (
        <>
          <p className="truncate text-base font-semibold text-foreground">{call.name || "Putting you through"}</p>
          <p role={incoming ? "alert" : "status"} className="text-sm text-muted-foreground">
            {PHASE[call.phase]}
            {call.since ? <> <Clock since={call.since} /></> : null}
            {call.route ? (call.route === "relay" ? " · Relay" : " · Direct") : ""}
            {call.muted ? " · Muted" : ""}
            {incoming && call.guest ? " from your customer link" : ""}
            {incoming && call.fromAI ? ", put through by the AI Receptionist" : ""}
          </p>
        </>
      )}
      {note && <p role="status" className={cn("text-sm text-muted-foreground", call && "mt-1")}>{note}</p>}
      {call && (
        <div className="mt-3 flex gap-2">
          {incoming ? (
            <>
              <button type="button" className={cn(round, "bg-green-700 text-white hover:bg-green-800")} onClick={() => void phone.accept()}>
                <Phone className="h-4 w-4" aria-hidden /> Accept
              </button>
              <button type="button" className={cn(round, "bg-destructive text-destructive-foreground hover:opacity-90")} onClick={() => phone.reject()}>
                <PhoneOff className="h-4 w-4" aria-hidden /> Reject
              </button>
            </>
          ) : (
            <>
              {call.phase === "connected" && (
                <button type="button" aria-pressed={call.muted} className={cn(round, "border border-border hover:bg-muted")} onClick={() => phone.mute()}>
                  {call.muted ? <MicOff className="h-4 w-4" aria-hidden /> : <Mic className="h-4 w-4" aria-hidden />} {call.muted ? "Unmute" : "Mute"}
                </button>
              )}
              <button type="button" className={cn(round, "bg-destructive text-destructive-foreground hover:opacity-90")} onClick={() => phone.hangUp()}>
                <PhoneOff className="h-4 w-4" aria-hidden /> End call
              </button>
            </>
          )}
        </div>
      )}
    </section>
  );
}

/**
 * The phone itself. In the app shell, so it rings on every page and a call
 * carries on while people move around.
 */
export function PhoneDock() {
  const user = useAuthStore((s) => s.user?.id);
  const { line, call, note } = usePhone();
  const qc = useQueryClient();
  useEffect(() => {
    if (!user) return;
    phone.start();
    return () => phone.stop();
  }, [user]);
  useEffect(() => {
    if (line === "ready") void keepRingingHere();
  }, [line]);
  // The history is written as a call starts and ends.
  const talking = !!call;
  useEffect(() => {
    const t = setTimeout(() => void qc.invalidateQueries({ queryKey: ["phone"] }), 400);
    return () => clearTimeout(t);
  }, [talking, qc]);
  useEffect(() => {
    if (!note || talking) return;
    const t = setTimeout(() => setPhone({ note: "" }), 8000);
    return () => clearTimeout(t);
  }, [note, talking]);

  if (line === "off") return null;
  return (
    <>
      <PickAI />
      {(call || note) && <CallCard className="fixed inset-x-3 bottom-20 z-50 shadow-lg sm:left-auto sm:right-6 sm:w-80 md:bottom-6" />}
    </>
  );
}
