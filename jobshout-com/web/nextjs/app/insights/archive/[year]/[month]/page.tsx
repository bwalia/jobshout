import type { Metadata } from "next";
import {
  FullArchivePage,
  archiveMetadata,
  parseArchiveParams,
  parsePage,
} from "@/components/insights/sidebar/FullArchivePage";

export const dynamic = "force-dynamic";

type Props = {
  params: { year: string; month: string };
  searchParams: Record<string, string | string[] | undefined>;
};

export function generateMetadata({ params, searchParams }: Props): Metadata {
  return archiveMetadata(parseArchiveParams(params), parsePage(searchParams.page));
}

export default function InsightsMonthArchivePage({ params, searchParams }: Props) {
  return <FullArchivePage filter={parseArchiveParams(params)} page={parsePage(searchParams.page)} />;
}
