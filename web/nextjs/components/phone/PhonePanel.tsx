"use client";

import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Bot, Phone, PhoneIncoming, PhoneMissed, PhoneOutgoing } from "lucide-react";
import { PageLayout } from "@/components/layout/PageLayout";
import { Badge, buttonPrimary, buttonSecondary, Card, duration, Empty, Loaded } from "@/components/receptionist/ui";
import { listPeople, listPhoneCalls, type CallRecord } from "@/lib/api/phone";
import { phone } from "@/lib/phone/client";
import { usePhone } from "@/lib/phone/store";

/** The call in the words of the person looking at it. */
function outcome(c: CallRecord): string {
  if (c.status === "connected") return "Connected";
  if (c.status === "ringing") return "Ringing";
  if (c.status === "rejected") return "Rejected";
  if (c.status === "ended") return "Ended";
  if (c.reason === "cancelled" && c.outgoing) return "Cancelled";
  if (c.reason === "busy" && c.outgoing) return "Busy";
  return c.outgoing ? "No answer" : "Missed";
}

function seconds(c: CallRecord): number {
  return c.answered_at && c.ended_at ? Math.round((Date.parse(c.ended_at) - Date.parse(c.answered_at)) / 1000) : 0;
}

/** Asks to show calls while JobShout is behind another tab. Browsers only allow asking on a click. */
function Notifications() {
  const [can, setCan] = useState<NotificationPermission | "none">("none");
  useEffect(() => { if (typeof Notification !== "undefined") setCan(Notification.permission); }, []);
  if (can !== "default") return null;
  return (
    <button type="button" className={buttonSecondary} onClick={() => void Notification.requestPermission().then(setCan)}>
      Show calls when I am in another tab
    </button>
  );
}

export function PhonePanel() {
  const { line, call, ai } = usePhone();
  const people = useQuery({ queryKey: ["phone", "people"], queryFn: listPeople, enabled: line !== "off", refetchInterval: 5000 });
  const calls = useQuery({ queryKey: ["phone", "calls"], queryFn: listPhoneCalls, enabled: line !== "off", refetchInterval: 15_000 });
  if (line === "off")
    return (
      <PageLayout title="Phone">
        <Empty>The phone is not switched on here, or your role does not include it.</Empty>
      </PageLayout>
    );
  const others = people.data?.filter((p) => !p.me);
  const ready = line === "ready" && !call;
  return (
    <PageLayout title="Phone" description="Call people in your workspace from the browser. You can be called while JobShout is open."
      actions={<><Notifications /><Badge tone={line === "ready" ? "good" : "warn"}>{line === "ready" ? "Ready for calls" : "Connecting…"}</Badge></>}>
      <div className="grid items-start gap-6 lg:grid-cols-2">
        <div className="space-y-6">
          <Card title="People" hint={ai ? `If they do not answer, the AI Receptionist for ${ai.name} takes the call.` : undefined}>
            <Loaded query={people}>
              {others?.length === 0 && <Empty>Nobody else here can use the phone yet.</Empty>}
              <ul className="divide-y divide-border">
                {others?.map((p) => (
                  <li key={p.id} className="flex items-center gap-3 py-2 text-sm">
                    <span className="min-w-0 flex-1 truncate font-medium">{p.name}</span>
                    <Badge tone={p.online ? "good" : "quiet"}>{p.online ? "Online" : "Offline"}</Badge>
                    <button type="button" className={buttonPrimary} disabled={!ready} aria-label={`Call ${p.name}`} onClick={() => void phone.call(p)}>
                      <Phone className="h-3.5 w-3.5" aria-hidden /> Call
                    </button>
                  </li>
                ))}
              </ul>
            </Loaded>
          </Card>
          {ai && (
            <Card title="AI Receptionist" hint={`Answers questions about ${ai.name} and takes messages.`}
              action={
                <button type="button" className={buttonPrimary} disabled={!!call} onClick={() => void phone.callAI(ai)}>
                  <Bot className="h-3.5 w-3.5" aria-hidden /> Call the AI
                </button>
              }>
              {null}
            </Card>
          )}
        </div>
        <Card title="Your calls" hint="Only you and the other person can see a call.">
          <Loaded query={calls}>
            {calls.data?.length === 0 && <Empty>No calls yet.</Empty>}
            <ul className="divide-y divide-border">
              {calls.data?.map((c) => {
                const Icon = c.outgoing ? PhoneOutgoing : c.status === "missed" ? PhoneMissed : PhoneIncoming;
                return (
                  <li key={c.id} className="flex items-center gap-3 py-2 text-sm">
                    <Icon className="h-4 w-4 shrink-0 text-muted-foreground" aria-label={c.outgoing ? "You called" : "They called"} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium">{c.with.name || "Name deleted"}</span>
                      <span className="block text-xs text-muted-foreground">
                        {new Date(c.started_at).toLocaleString("en-GB", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })}
                        {seconds(c) ? ` · ${duration(seconds(c))}` : ""}
                      </span>
                    </span>
                    {c.with.guest && <Badge tone="quiet">Customer</Badge>}
                    {c.from_ai && <Badge tone="quiet">From the AI</Badge>}
                    {c.ai && <Badge tone="quiet">AI answered</Badge>}
                    <Badge tone={outcome(c) === "Missed" ? "bad" : c.answered_at ? "good" : "quiet"}>{outcome(c)}</Badge>
                  </li>
                );
              })}
            </ul>
          </Loaded>
        </Card>
      </div>
    </PageLayout>
  );
}
