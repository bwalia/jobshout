import Link from "next/link";
import { BetaBanner } from "@/components/layout/BetaBanner";
import { BrandLockup } from "@/components/brand/BrandMark";
import { AuthShowcase } from "@/components/auth/AuthShowcase";
import { AuthDeployStamp } from "@/components/auth/AuthDeployStamp";

const footerLink =
  "rounded-sm hover:text-[#16213a] hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#2a3f8a]";

// Sign in, sign up and the Google callback share this frame: the brand
// showcase on the left (desktop only), the form card on the right. The auth
// pages use a fixed light palette, whatever the saved theme.
export default function AuthLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <div className="flex min-h-screen flex-col bg-[#f7f5f0] text-[#16213a]">
      <BetaBanner tone="auth" />
      <div className="flex flex-1">
        <AuthShowcase />

        <main className="relative flex flex-1 flex-col items-center justify-center px-4 pb-14 pt-10 sm:px-6">
          <div className="w-full max-w-[440px]">
            <div className="mb-8 flex justify-center lg:hidden">
              <BrandLockup />
            </div>
            <div className="rounded-[20px] border border-[#e7e3da] bg-white p-6 shadow-[0_20px_50px_rgba(22,33,58,.08)] sm:p-10">
              {children}
            </div>
            <p className="mt-6 text-center text-xs text-[#5b6475]">
              <span aria-hidden="true">🔒</span> Secured with encrypted sign-in
            </p>
            <nav aria-label="Legal and help" className="mt-2 text-center text-xs text-[#5b6475]">
              {/* TODO: /terms and /privacy are placeholders until the legal pages exist. */}
              <Link href="/terms" className={footerLink}>
                Terms
              </Link>
              <span aria-hidden="true" className="mx-2">·</span>
              <Link href="/privacy" className={footerLink}>
                Privacy
              </Link>
              <span aria-hidden="true" className="mx-2">·</span>
              <Link href="/help" className={footerLink}>
                Help
              </Link>
            </nav>
          </div>
          <AuthDeployStamp />
        </main>
      </div>
    </div>
  );
}
