"use client";

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Download } from "lucide-react";
import { saveEntry } from "@/lib/api/receptionist";
import { receptionistKeys, useReceptionistAction } from "@/lib/hooks/useReceptionist";
import { MAX_KNOWLEDGE, onlyNew, parseEntries, readCsv, size, TEMPLATE, type Parsed } from "@/lib/receptionist/import";
import type { Entry, EntryInput } from "@/lib/types/receptionist";
import { buttonPrimary, buttonSecondary, Card, Field } from "./ui";

/** Adds many services, FAQs and facts from one CSV file, all as drafts. */
export function Import({ business, existing, onDone }: { business: string; existing: Entry[]; onDone: () => void }) {
  const [parsed, setParsed] = useState<Parsed>();
  const [error, setError] = useState("");
  const qc = useQueryClient();
  const add = useReceptionistAction(
    async (entries: EntryInput[]) => {
      try {
        for (const e of entries) await saveEntry(business, e);
      } finally {
        // Those saved before a failure show, and are skipped on a second try.
        await qc.invalidateQueries({ queryKey: receptionistKeys.business(business) });
      }
    },
    { done: "Imported as drafts. Check them, then approve.", failed: "Could not import everything" },
    []
  );

  const choose = async (file?: File) => {
    setParsed(undefined);
    setError("");
    if (!file) return;
    try {
      setParsed(parseEntries(await readCsv(file)));
    } catch (e) {
      setError((e as Error).message);
    }
  };

  const fresh = parsed ? onlyNew(parsed.entries, existing) : [];
  const repeats = parsed ? parsed.entries.length - fresh.length : 0;
  const total = size(existing) + size(fresh);
  const tooLong = fresh.length > 0 && total > MAX_KNOWLEDGE;

  return (
    <Card title="Import a file" hint="A CSV file, from Excel or Google Sheets. Everything arrives as a draft, so callers hear nothing until you approve it.">
      <div className="space-y-3">
        <a className={buttonSecondary} download="receptionist-example.csv" href={`data:text/csv;charset=utf-8,${encodeURIComponent(`\uFEFF${TEMPLATE}`)}`}>
          <Download className="h-3.5 w-3.5" /> Download an example
        </a>
        <Field label="CSV file">
          <input type="file" accept=".csv,text/csv" disabled={add.isPending} className="block text-sm" onChange={(e) => void choose(e.target.files?.[0])} />
        </Field>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {parsed && (
          <div role="status" className="space-y-1 text-sm text-foreground">
            <p>{fresh.length} to import{repeats > 0 && `, ${repeats} already here and skipped`}.</p>
            {parsed.problems.length > 0 && (
              <ul className="list-disc pl-5 text-destructive">
                {parsed.problems.map((p) => <li key={p}>{p}</li>)}
              </ul>
            )}
            {tooLong && (
              <p className="text-destructive">
                That is {total} characters with what is already here. The most is {MAX_KNOWLEDGE}, so shorten or remove some.
              </p>
            )}
          </div>
        )}
        <div className="flex gap-2">
          <button type="button" className={buttonPrimary} disabled={!fresh.length || tooLong || add.isPending} onClick={() => add.mutate(fresh, { onSuccess: onDone })}>
            {add.isPending ? "Importing…" : "Import as drafts"}
          </button>
          <button type="button" className={buttonSecondary} disabled={add.isPending} onClick={onDone}>Cancel</button>
        </div>
      </div>
    </Card>
  );
}
