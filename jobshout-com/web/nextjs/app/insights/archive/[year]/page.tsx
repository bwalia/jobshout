import type { Metadata } from "next";
import {
  FullArchivePage,
  archiveMetadata,
  parseArchiveParams,
  parsePage,
} from "@/components/insights/sidebar/FullArchivePage";

export const dynamic = "force-dynamic";

type Props = {
  params: { year: string };
  searchParams: Record<string, string | string[] | undefined>;
};

export function generateMetadata({ params, searchParams }: Props): Metadata {
  return archiveMetadata(parseArchiveParams({ year: params.year }), parsePage(searchParams.page));
}

export default function InsightsYearArchivePage({ params, searchParams }: Props) {
  return (
    <FullArchivePage
      filter={parseArchiveParams({ year: params.year })}
      page={parsePage(searchParams.page)}
    />
  );
}
