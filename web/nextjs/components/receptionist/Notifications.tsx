"use client";

import { useState } from "react";
import { addAlertChannel, deleteAlertChannel, testAlertChannel, updateBusiness } from "@/lib/api/receptionist";
import { receptionistKeys, useAlertChannels, useReceptionistAction } from "@/lib/hooks/useReceptionist";
import { cn } from "@/lib/utils/cn";
import type { AlertKind, Alerts, Business } from "@/lib/types/receptionist";
import { Badge, buttonDanger, buttonSecondary, Card, Empty, Field, inputClass, Loaded, SaveRow, Tick } from "./ui";

const KINDS: { kind: AlertKind; label: string }[] = [
  { kind: "message", label: "A caller left a message" },
  { kind: "urgent", label: "A call sounded urgent" },
  { kind: "transferred", label: "A caller was put through" },
  { kind: "unanswered", label: "A question could not be answered" },
  { kind: "failed", label: "A call had a fault" },
];
const typeName = (t: string) => (t === "teams" ? "Microsoft Teams" : "Slack");

function AddChannel() {
  const [name, setName] = useState("");
  const [type, setType] = useState("slack");
  const [url, setUrl] = useState("");
  const add = useReceptionistAction(() => addAlertChannel({ name: name.trim(), channel_type: type, webhook_url: url.trim() }),
    { done: "Channel added. Tick it above to use it for this business.", failed: "Could not add the channel" }, [receptionistKeys.channels()]);
  return (
    <Card title="Add a channel" hint="In Slack or Teams, create an incoming webhook and paste its address here. Anyone with the address can post to the channel, so it is not shown again on this screen.">
      <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); add.mutate(undefined, { onSuccess: () => { setName(""); setUrl(""); } }); }}>
        <Field label="Channel name"><input required className={inputClass} placeholder="Front desk" value={name} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label="Where"><select className={inputClass} value={type} onChange={(e) => setType(e.target.value)}><option value="slack">Slack</option><option value="teams">Microsoft Teams</option></select></Field>
        <Field label="Webhook address" className="min-w-60 flex-1"><input required type="password" autoComplete="off" pattern="https://.+" title="An address starting with https://" className={cn(inputClass, "w-full")} value={url} onChange={(e) => setUrl(e.target.value)} /></Field>
        <button type="submit" className={cn(buttonSecondary, "py-2")} disabled={add.isPending}>Add channel</button>
      </form>
    </Card>
  );
}

export function Notifications({ b }: { b: Business }) {
  const channels = useAlertChannels();
  const [stored, setStored] = useState<Alerts>(b.alerts);
  const [a, setA] = useState(stored);
  const save = useReceptionistAction((alerts: Alerts) => updateBusiness(b.id, { alerts }), { done: "Notifications saved", failed: "Could not save notifications" });
  // The reason can hold the channel's secret address, so it is not shown.
  const test = useReceptionistAction(testAlertChannel, { done: "Test sent. Check the channel.", failed: "The channel did not accept the test. Check its webhook address.", hideReason: true }, []);
  const remove = useReceptionistAction(deleteAlertChannel, { done: "Channel removed", failed: "Could not remove the channel" });
  const flip = <T,>(list: T[], v: T, on: boolean) => (on ? [...list, v] : list.filter((x) => x !== v));
  // A channel removed by someone else is dropped rather than sent back.
  const known = (ids: string[]) => ids.filter((id) => channels.data?.some((c) => c.id === id));
  const next = { ...a, channels: known(a.channels) };
  const key = (x: Alerts) => JSON.stringify([[...x.channels].sort(), [...x.on].sort(), x.details]);
  // The server reads "none" as "the usual ones", so none is not offered.
  const nothing = a.on.length === 0;

  return (
    <div className="space-y-4">
      <Card title={`Who hears about ${b.name}'s calls`} hint="Channels belong to your workspace. Each business chooses its own.">
        <Loaded query={channels}>
          <form onSubmit={(e) => { e.preventDefault(); save.mutate(next, { onSuccess: (x) => { setStored(x.alerts); setA(x.alerts); } }); }}>
            {channels.data?.length ? (
              <ul className="space-y-2">
                {channels.data.map((c) => (
                  <li key={c.id} className="flex flex-wrap items-center gap-2">
                    <Tick label={c.name} checked={a.channels.includes(c.id)} onChange={(on) => setA({ ...a, channels: flip(a.channels, c.id, on) })} />
                    <Badge tone="quiet">{typeName(c.type)}</Badge>
                    {!c.enabled && <Badge tone="warn">Switched off</Badge>}
                    <span className="ml-auto flex gap-1">
                      <button type="button" className={buttonSecondary} aria-label={`Send a test to ${c.name}`} disabled={test.isPending} onClick={() => test.mutate(c.id)}>Send a test</button>
                      <button type="button" className={buttonDanger} aria-label={`Remove ${c.name}`} disabled={remove.isPending}
                        onClick={() => window.confirm(`Remove ${c.name} from the whole workspace? Every business and any task notifications using it stop.`) && remove.mutate(c.id)}>
                        Remove
                      </button>
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <Empty>No channels yet. Add one below.</Empty>
            )}
            <fieldset className="mt-4 space-y-1">
              <legend className="mb-1 text-xs font-semibold">Tell them when</legend>
              {KINDS.map((k) => <Tick key={k.kind} label={k.label} checked={a.on.includes(k.kind)} onChange={(on) => setA({ ...a, on: flip(a.on, k.kind, on) })} />)}
            </fieldset>
            {nothing && <p className="mt-2 text-xs text-destructive">Choose at least one. To stop notifications, untick every channel instead.</p>}
            <div className="mt-4">
              <Tick label="Include the caller's name, number and message" checked={a.details} onChange={(details) => setA({ ...a, details })}
                hint="Off by default. Copies in Slack or Teams are not deleted when the call is deleted here." />
            </div>
            <SaveRow dirty={key(next) !== key({ ...stored, channels: known(stored.channels) })} busy={save.isPending} disabled={nothing} label="Save notifications" />
          </form>
        </Loaded>
      </Card>
      <AddChannel />
    </div>
  );
}
