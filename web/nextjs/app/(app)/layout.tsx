"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { AppShell } from "@/components/layout/AppShell";
import { useAuthStore } from "@/lib/store/auth-store";
import { fetchCurrentUser } from "@/lib/auth/auth";

export default function AppLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const router = useRouter();
  const { isAuthenticated, isLoading, setUser, setLoading } = useAuthStore();

  useEffect(() => {
    async function hydrateUser() {
      setLoading(true);
      const user = await fetchCurrentUser();
      if (user) {
        setUser(user);
      } else {
        setUser(null);
        router.replace("/login");
      }
    }

    if (!isAuthenticated && !isLoading) {
      void hydrateUser();
    } else if (isLoading) {
      void hydrateUser();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // While the session loads (a fresh page load), the menu and top bar are
  // already there and only the content area shows a skeleton; this used to
  // be a blank full-screen "Loading…". Client navigation never comes here:
  // this layout persists across route changes.
  if (isLoading) {
    return <AppShell ready={false}>{null}</AppShell>;
  }

  if (!isAuthenticated) {
    return null;
  }

  return <AppShell>{children}</AppShell>;
}
