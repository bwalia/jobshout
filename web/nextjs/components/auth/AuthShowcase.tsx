import Image from "next/image";
import { Megaphone, ReceiptText, Users } from "lucide-react";

// Left half of the sign-in and sign-up pages: brand, promise and a static
// picture of the product at work. Everything in the preview is decorative
// (aria-hidden); the agents in it are examples, not live data.
//
// The specialist count is not public (GET /agent-schemas needs a session),
// so the status pill says "AI specialists ready to work" without a number.

const AGENTS = [
  {
    name: "Hiring Assistant",
    task: "Screening 20 CVs · Sales Executive",
    icon: Users,
    tile: "bg-[#fdf1dc] text-[#a86a0c]",
    status: { label: "Running", cls: "bg-[#fdf1dc] text-[#8a5a08]" },
    progress: 62,
  },
  {
    name: "Facebook Page Manager",
    task: "This week's content plan",
    icon: Megaphone,
    tile: "bg-[#e6eeff] text-[#2a4fb0]",
    status: { label: "In review", cls: "bg-[#e6eeff] text-[#2a4596]" },
  },
  {
    name: "Credit Controller",
    task: "8 payment reminders drafted",
    icon: ReceiptText,
    tile: "bg-[#e3f5ea] text-[#1d7a45]",
    status: { label: "Done", cls: "bg-[#e3f5ea] text-[#17693a]" },
  },
] as const;

function ProductPreview() {
  return (
    <div aria-hidden="true" className="relative mt-10 h-[330px] w-[520px] max-w-full select-none">
      {/* Agents at work */}
      <div className="auth-float absolute left-0 top-0 w-[410px] rounded-2xl bg-white p-5 text-[#16213a] shadow-[0_30px_60px_-12px_rgba(0,0,0,.45),0_12px_24px_-8px_rgba(0,0,0,.25)]">
        <div className="mb-3.5 flex items-center justify-between">
          <span className="text-[11px] font-bold tracking-[.08em] text-[#5b6475]">AGENTS AT WORK</span>
          <span className="inline-flex items-center gap-1.5 rounded-full bg-[#e3f5ea] px-2 py-0.5 text-[11px] font-semibold text-[#17693a]">
            <span className="h-1.5 w-1.5 rounded-full bg-[#22a05a]" />3 active
          </span>
        </div>
        <ul className="space-y-1">
          {AGENTS.map((a) => {
            const Icon = a.icon;
            return (
              <li key={a.name} className="flex items-center gap-3 rounded-xl px-1 py-2">
                <span className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-lg ${a.tile}`}>
                  <Icon className="h-[18px] w-[18px]" strokeWidth={2.2} />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13.5px] font-semibold leading-5">{a.name}</span>
                  <span className="block truncate text-[12px] leading-4 text-[#5b6475]">{a.task}</span>
                  {"progress" in a && (
                    <span className="mt-1.5 block h-1 w-full overflow-hidden rounded-full bg-[#f3ead8]">
                      <span className="block h-full rounded-full bg-[#e0a43a]" style={{ width: `${a.progress}%` }} />
                    </span>
                  )}
                </span>
                <span className={`shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold ${a.status.cls}`}>
                  {a.status.label}
                </span>
              </li>
            );
          })}
        </ul>
        <p className="mt-2 border-t border-[#efece5] pt-3 text-[11.5px] text-[#5b6475]">12 tasks finished today</p>
      </div>

      {/* Needs your approval: overlaps the first card's footer, below its pills */}
      <div className="auth-float-delayed absolute left-[238px] top-[228px] w-[280px] rounded-2xl bg-white p-4 text-[#16213a] shadow-[0_30px_60px_-12px_rgba(0,0,0,.5),0_12px_24px_-8px_rgba(0,0,0,.3)]">
        <div className="mb-2 flex items-center gap-1.5 text-[11px] font-bold tracking-[.08em] text-[#8a5a08]">
          <span className="h-1.5 w-1.5 rounded-full bg-[#e0a43a]" />
          NEEDS YOUR APPROVAL
        </div>
        <p className="text-[13px] leading-[1.45] text-[#2b3445]">
          <span className="font-semibold text-[#16213a]">Credit Controller</span> wants to send 8 reminder emails to
          overdue clients.
        </p>
        <div className="mt-3 flex gap-2">
          <span className="flex-1 rounded-lg border border-[#d9d5cc] py-1.5 text-center text-[12.5px] font-semibold text-[#16213a]">
            Review
          </span>
          <span className="flex-1 rounded-lg bg-[#16213a] py-1.5 text-center text-[12.5px] font-semibold text-white">
            Approve
          </span>
        </div>
      </div>
    </div>
  );
}

export function AuthShowcase() {
  return (
    <section
      aria-label="About JobShout"
      className="relative hidden overflow-hidden bg-[#14213b] px-14 py-11 text-white lg:flex lg:w-[53%] lg:flex-col"
    >
      {/* Glows + a grid that fades out toward the edges */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0"
        style={{
          backgroundImage:
            "radial-gradient(ellipse 60% 50% at 0% 0%, rgba(43,68,112,.9), transparent 70%), radial-gradient(ellipse 55% 45% at 100% 100%, rgba(122,93,31,.55), transparent 70%)",
        }}
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0"
        style={{
          backgroundImage:
            "linear-gradient(rgba(255,255,255,.04) 1px, transparent 1px), linear-gradient(90deg, rgba(255,255,255,.04) 1px, transparent 1px)",
          backgroundSize: "40px 40px",
          maskImage: "radial-gradient(ellipse 70% 65% at 50% 45%, #000 30%, transparent 100%)",
          WebkitMaskImage: "radial-gradient(ellipse 70% 65% at 50% 45%, #000 30%, transparent 100%)",
        }}
      />

      <div className="relative flex flex-1 flex-col">
        <span className="inline-flex items-center gap-2.5">
          <Image
            src="/brand/logo-glyph-on-dark.svg"
            alt=""
            aria-hidden
            width={34}
            height={34}
            unoptimized
            className="shrink-0"
          />
          <span className="font-display text-[26px] font-bold leading-none tracking-[-0.02em]">
            Job<span className="text-[#d4a945]">Shout</span>
          </span>
        </span>

        <div className="my-auto pt-10">
          <span className="inline-flex items-center gap-2 rounded-full border border-white/[.14] bg-white/[.08] px-3 py-1 text-[13px] font-medium text-[#dbe3f0]">
            <span className="h-2 w-2 rounded-full bg-[#3ddc84] shadow-[0_0_0_3px_rgba(61,220,132,.2),0_0_10px_rgba(61,220,132,.7)]" />
            AI specialists ready to work
          </span>

          <h2 className="mt-6 font-display text-[50px] font-bold leading-[1.05] tracking-[-1.6px]">
            Your AI team,
            <br />
            <span className="bg-gradient-to-r from-[#f3d27a] to-[#d4a945] bg-clip-text text-transparent">
              one command away.
            </span>
          </h2>
          <p className="mt-5 max-w-[520px] text-[16.5px] leading-relaxed text-[#c3cde0]">
            Describe a job in plain English. JobShout&apos;s specialists plan it, run it in your real tools, and wait
            for your approval before anything important happens.
          </p>

          <ProductPreview />
        </div>

        <ul className="mt-10 flex flex-wrap gap-x-7 gap-y-2 text-[13px] text-[#aab6cc]">
          <li>
            <span aria-hidden="true">🛡️</span> Approval before irreversible actions
          </li>
          <li>
            <span aria-hidden="true">🔌</span> Works in your real tools
          </li>
        </ul>
      </div>
    </section>
  );
}
