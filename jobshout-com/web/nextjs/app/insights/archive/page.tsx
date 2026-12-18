import type { Metadata } from "next";
import {
  FullArchivePage,
  archiveMetadata,
  parsePage,
} from "@/components/insights/sidebar/FullArchivePage";

export const dynamic = "force-dynamic";

type Props = { searchParams: Record<string, string | string[] | undefined> };

export function generateMetadata({ searchParams }: Props): Metadata {
  return archiveMetadata({}, parsePage(searchParams.page));
}

export default function InsightsArchivePage({ searchParams }: Props) {
  return <FullArchivePage filter={{}} page={parsePage(searchParams.page)} />;
}
