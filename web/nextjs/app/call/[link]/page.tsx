import type { Metadata } from "next";
import { CustomerCall } from "@/components/phone/CustomerCall";

// The address is what lets a customer in: keep it out of search and referrers.
export const metadata: Metadata = {
  title: "Call us",
  description: "Call from your browser.",
  robots: { index: false, follow: false },
  referrer: "no-referrer",
};

export default function Page({ params }: { params: { link: string } }) {
  return <CustomerCall link={params.link} />;
}
