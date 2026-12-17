import type { Metadata } from "next";
import {
  FullArchivePage,
  archiveMetadata,
  parseArchiveParams,
  parsePage,
} from "@/components/insights/sidebar/FullArchivePage";

export const dynamic = "force-dynamic";

type Props = {
  params: { week: string };
  searchParams: Record<string, string | string[] | undefined>;
};

export function generateMetadata({ params, searchParams }: Props): Metadata {
  return archiveMetadata(parseArchiveParams({ week: params.week }), parsePage(searchParams.page));
}

export default function InsightsWeekArchivePage({ params, searchParams }: Props) {
  return (
    <FullArchivePage
      filter={parseArchiveParams({ week: params.week })}
      page={parsePage(searchParams.page)}
    />
  );
}
