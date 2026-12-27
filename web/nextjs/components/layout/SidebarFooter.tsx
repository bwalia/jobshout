"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { LogOut, Moon, Sun, User, ChevronUp } from "lucide-react";
import { useTheme } from "next-themes";
import { useAuthStore } from "@/lib/store/auth-store";
import { clearTokens } from "@/lib/auth/auth";
import { stopRingingHere } from "@/lib/phone/push";
import { cn } from "@/lib/utils/cn";
import { useHealth } from "@/lib/hooks/useHealth";
import { formatDeployIdentity } from "@/lib/deploy-identity";
import {
  TEXT_SIZES,
  applyTextSize,
  readTextSize,
  type TextSize,
} from "@/lib/text-size";

function initials(name: string): string {
  return name
    .split(" ")
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0].toUpperCase())
    .join("");
}

export function SidebarFooter({ collapsed }: { collapsed: boolean }) {
  const router = useRouter();
  const { user, logout } = useAuthStore();
  const { resolvedTheme, setTheme } = useTheme();
  const [mounted, setMounted] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => setMounted(true), []);

  useEffect(() => {
    function onDoc(e: MouseEvent) {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
      }
    }
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, []);

  const label = user?.full_name ?? "Account";
  const avatar = useMemo(
    () => (user?.full_name ? initials(user.full_name) : "?"),
    [user?.full_name]
  );
  const isDark = mounted && resolvedTheme === "dark";
  const health = useHealth();

  async function handleLogout() {
    // First: it needs the login, and calls must not ring for someone signed out.
    // Without a connection it must not keep them from signing out.
    await Promise.race([stopRingingHere().catch(() => {}), new Promise((ok) => setTimeout(ok, 2000))]);
    clearTokens();
    logout();
    router.replace("/login");
  }

  if (collapsed) {
    return (
      <div className="flex flex-col items-center gap-2 border-t border-sidebar-border px-2 py-3">
        <TextSizeButton />
        <button
          type="button"
          onClick={() => setTheme(isDark ? "light" : "dark")}
          className="flex h-10 w-10 items-center justify-center rounded-lg text-sidebar-foreground hover:bg-sidebar-muted hover:text-foreground"
          aria-label={isDark ? "Switch to light colours" : "Switch to dark colours"}
          title={isDark ? "Switch to light colours" : "Switch to dark colours"}
        >
          {isDark ? <Sun className="h-5 w-5" /> : <Moon className="h-5 w-5" />}
        </button>
        <div ref={menuRef} className="relative">
          <button
            type="button"
            onClick={() => setMenuOpen((v) => !v)}
            className="flex h-10 w-10 items-center justify-center rounded-lg bg-primary text-sm font-bold text-primary-foreground"
            aria-label="Account menu"
            aria-expanded={menuOpen}
          >
            {avatar}
          </button>
          {menuOpen && (
            <AccountMenu
              onProfile={() => {
                setMenuOpen(false);
                router.push("/panel/settings");
              }}
              onLogout={handleLogout}
              align="left"
            />
          )}
        </div>
        <BuildStamp info={health.data} collapsed />
      </div>
    );
  }

  return (
    <div className="border-t border-sidebar-border px-2 py-2">
      <div className="flex items-center gap-2">
        <div ref={menuRef} className="relative min-w-0 flex-1">
          <button
            type="button"
            onClick={() => setMenuOpen((v) => !v)}
            className={cn(
              "flex w-full items-center gap-2 rounded-lg px-1.5 py-1 text-left transition-colors",
              "hover:bg-sidebar-muted",
              menuOpen && "bg-sidebar-muted"
            )}
            aria-haspopup="true"
            aria-expanded={menuOpen}
          >
            <span
              aria-hidden
              className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-primary-tint font-display text-xs font-bold text-primary"
            >
              {avatar}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm font-semibold leading-5 text-foreground">
                {label}
              </span>
              <span
                className="block truncate font-mono text-2xs leading-4 text-muted-foreground"
                title={health.data ? formatDeployIdentity(health.data) || health.data.version : user?.email}
              >
                {health.data?.version ?? user?.email}
              </span>
            </span>
            <ChevronUp
              className={cn(
                "h-3.5 w-3.5 shrink-0 text-muted-foreground transition-transform",
                !menuOpen && "rotate-180"
              )}
            />
          </button>
          {menuOpen && (
            <AccountMenu
              onProfile={() => {
                setMenuOpen(false);
                router.push("/panel/settings");
              }}
              onLogout={handleLogout}
              align="left"
            />
          )}
        </div>
        <TextSizeButton />
        <button
          type="button"
          onClick={() => setTheme(isDark ? "light" : "dark")}
          className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg text-sidebar-foreground hover:bg-sidebar-muted hover:text-foreground"
          aria-label={isDark ? "Switch to light colours" : "Switch to dark colours"}
          title={isDark ? "Switch to light colours" : "Switch to dark colours"}
        >
          {isDark ? <Sun className="h-5 w-5" /> : <Moon className="h-5 w-5" />}
        </button>
      </div>
    </div>
  );
}

/** Steps Standard → Large → Largest → Standard. The Help page has the same
 *  choice spelled out. */
function TextSizeButton() {
  const [size, setSize] = useState<TextSize>("standard");
  useEffect(() => setSize(readTextSize()), []);
  const i = TEXT_SIZES.findIndex((t) => t.value === size);
  const next = TEXT_SIZES[(i + 1) % TEXT_SIZES.length];
  const label = `Text size: ${TEXT_SIZES[i].label}. Change to ${next.label}`;
  return (
    <button
      type="button"
      onClick={() => {
        applyTextSize(next.value);
        setSize(next.value);
      }}
      className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg font-semibold text-sidebar-foreground hover:bg-sidebar-muted hover:text-foreground"
      aria-label={label}
      title={label}
    >
      <span aria-hidden className={size === "standard" ? "text-sm" : "text-base"}>
        A{size === "largest" ? "++" : size === "large" ? "+" : ""}
      </span>
    </button>
  );
}

function AccountMenu({
  onProfile,
  onLogout,
  align,
}: {
  onProfile: () => void;
  onLogout: () => void;
  align: "left" | "right";
}) {
  return (
    <div
      role="menu"
      className={cn(
        "absolute bottom-full z-50 mb-2 w-52 rounded-lg border border-border bg-popover p-1 shadow-card-hover",
        align === "left" ? "left-0" : "right-0"
      )}
    >
      <button
        type="button"
        role="menuitem"
        onClick={onProfile}
        className="flex w-full items-center gap-2.5 rounded-md px-3 py-2.5 text-base font-medium hover:bg-secondary"
      >
        <User className="h-4 w-4 text-muted-foreground" />
        Profile & workspace
      </button>
      <button
        type="button"
        role="menuitem"
        onClick={onLogout}
        className="flex w-full items-center gap-2.5 rounded-md px-3 py-2.5 text-base font-medium text-destructive hover:bg-destructive/10"
      >
        <LogOut className="h-4 w-4" />
        Sign out
      </button>
    </div>
  );
}

function BuildStamp({
  info,
  collapsed,
}: {
  info?: {
    version: string;
    env?: string;
    git_sha?: string;
    build_id?: string;
    deployed_at?: string;
  };
  collapsed?: boolean;
}) {
  if (!info?.version) return null;
  const line = formatDeployIdentity(info);
  const title = line || info.version;

  if (collapsed) {
    return (
      <span
        className="max-w-full truncate px-0.5 text-center font-mono text-2xs leading-tight text-muted-foreground"
        title={title}
      >
        {info.version}
      </span>
    );
  }

  return (
    <p
      className="mt-0.5 truncate px-1.5 font-mono text-2xs leading-tight text-muted-foreground"
      title={title}
    >
      {line || info.version}
    </p>
  );
}
