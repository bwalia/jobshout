"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import {
  AlertTriangle,
  Archive,
  CheckCircle2,
  Clock,
  ChevronDown,
  Clapperboard,
  ImageIcon,
  Newspaper,
  Plus,
  Search,
} from "lucide-react";
import { GenerateArticleDialog } from "@/components/blog/GenerateArticleDialog";
import { StoredImage } from "@/components/image/StoredImage";
import { SignalDot } from "@/components/ui/signal-dot";
import { resolveStoredImageSrc } from "@/lib/api/images";
import {
  artifactsFromBlogRuns,
  artifactsFromImages,
  artifactsFromVideoRuns,
  sortArtifacts,
} from "@/lib/artifacts";
import { useAllAgents } from "@/lib/hooks/useAgents";
import { useVideoRuns } from "@/lib/hooks/useVideoRuns";
import { useUiStore } from "@/lib/store/ui-store";
import { agentHref } from "@/lib/agents/links";
import { useBlogRuns } from "@/lib/hooks/useBlog";
import { useGeneratedImages } from "@/lib/hooks/useImages";
import {
  ARTIFACT_KINDS,
  type ArtifactFilter,
  type ArtifactItem,
} from "@/lib/types/artifact";
import { cn } from "@/lib/utils/cn";

const STATUS_META: Record<
  string,
  { label: string; icon: React.ElementType; className: string }
> = {
  pending: {
    label: "Queued",
    icon: Clock,
    className: "bg-status-todo/15 text-status-todo",
  },
  running: {
    label: "Writing",
    icon: Clock,
    className: "bg-status-progress/15 text-status-progress",
  },
  completed: {
    label: "Ready",
    icon: CheckCircle2,
    className: "bg-status-done/15 text-status-done",
  },
  failed: {
    label: "Failed",
    icon: AlertTriangle,
    className: "bg-status-blocked/15 text-status-blocked",
  },
  cancelled: {
    label: "Stopped",
    icon: Archive,
    className: "bg-muted text-muted-foreground",
  },
};

function parseFilter(value: string | null): ArtifactFilter {
  if (value && ARTIFACT_KINDS.some((k) => k.id === value)) {
    return value as ArtifactFilter;
  }
  return "all";
}

function StatusBadge({ status }: { status: string }) {
  const meta = STATUS_META[status] ?? STATUS_META.pending;
  const Icon = meta.icon;
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-2xs font-medium",
        meta.className
      )}
    >
      <Icon className="h-3 w-3" />
      {meta.label}
    </span>
  );
}

function KindBadge({ kind }: { kind: ArtifactItem["kind"] }) {
  const label = ARTIFACT_KINDS.find((k) => k.id === kind)?.singular ?? kind;
  return (
    <span className="text-[10px] font-mono uppercase tracking-wider text-muted-foreground">
      {label}
    </span>
  );
}

function ArtifactCard({ item }: { item: ArtifactItem }) {
  const inner = (
    <>
      {(item.kind === "image" || item.imageUrl) && (
        <div className="mb-3 overflow-hidden rounded-lg bg-muted">
          {item.imageUrl ? (
            <StoredImage
              src={item.imageUrl}
              alt={item.title}
              loading="lazy"
              className="aspect-video w-full object-cover"
            />
          ) : (
            <div className="flex aspect-video w-full items-center justify-center text-xs text-muted-foreground">
              not stored
            </div>
          )}
        </div>
      )}
      <div className="flex items-start justify-between gap-3">
        <KindBadge kind={item.kind} />
        {item.status ? <StatusBadge status={item.status} /> : null}
      </div>
      <h3 className="mt-2 line-clamp-2 text-sm font-semibold text-foreground">
        {item.title}
      </h3>
      {item.subtitle && (
        <p className="mt-1.5 line-clamp-2 text-xs text-muted-foreground">
          {item.subtitle}
        </p>
      )}
      {item.excerpt && (
        <p className="mt-2 line-clamp-3 text-sm text-foreground/80">{item.excerpt}</p>
      )}
      {item.status === "running" && item.meta && (
        <p className="mt-3 flex items-center gap-2 rounded bg-muted/60 px-2 py-1.5 text-2xs text-foreground/80">
          <SignalDot status="live" size="sm" />
          <span className="truncate">{item.meta}</span>
        </p>
      )}
      <div className="mt-auto flex items-center justify-between gap-3 pt-4 text-2xs text-muted-foreground">
        <span className="truncate">
          {[item.agentName, item.status === "running" ? null : item.meta].filter(Boolean).join(" · ")}
        </span>
        {item.createdAt && (
          <time dateTime={item.createdAt}>
            {new Date(item.createdAt).toLocaleDateString()}
          </time>
        )}
      </div>
    </>
  );

  const className =
    "group flex h-full flex-col rounded-xl border border-border bg-card p-5 shadow-card transition-shadow hover:shadow-card-hover";

  // An app route: an article, or an image drawn for one. The picture stays
  // reachable through its own link, beside the card link (no nested <a>).
  if (item.href?.startsWith("/")) {
    if (item.kind !== "image" || !item.imageUrl) {
      return (
        <Link href={item.href} className={className}>
          {inner}
        </Link>
      );
    }
    return (
      <div className={className}>
        <Link href={item.href} className="flex flex-1 flex-col">
          {inner}
        </Link>
        <a
          href={resolveStoredImageSrc(item.imageUrl)}
          target="_blank"
          rel="noreferrer"
          className="mt-2 self-start text-2xs text-muted-foreground hover:text-foreground hover:underline"
        >
          Open image
        </a>
      </div>
    );
  }

  // Any other image's href is the stored file on the API host.
  if (item.href && item.kind === "image") {
    return (
      <a href={item.href} target="_blank" rel="noreferrer" className={className}>
        {inner}
      </a>
    );
  }

  return <div className={className}>{inner}</div>;
}

export function ArtifactsPanel() {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const filter = parseFilter(searchParams.get("kind"));
  const [searchQuery, setSearchQuery] = useState("");
  const [isCreateOpen, setIsCreateOpen] = useState(false);

  const blogs = useBlogRuns({ per_page: 50 });
  const images = useGeneratedImages(50);
  const videos = useVideoRuns();
  const { data: agentsPage } = useAllAgents();
  const openRunDialog = useUiStore((s) => s.openRunDialog);

  // Who made what: agent names by id, and the specialists by builtin, so a
  // video opens in its Workspace and "New output" can start the right one.
  const agents = useMemo(() => agentsPage?.data ?? [], [agentsPage]);
  const builtinAgent = (b: string) => agents.find((a) => a.metadata?.builtin === b);

  const items = useMemo(() => {
    const names = new Map(agents.map((a) => [a.id, a.name]));
    const nameOf = (id: string | null | undefined) => (id ? names.get(id) : undefined);
    const videoAgent = agents.find((a) => a.metadata?.builtin === "video_producer");
    const workspaceOf = (id?: string) => {
      const a = id ?? videoAgent?.id;
      return a ? agentHref(a, "workspace") : undefined;
    };
    const articleItems = artifactsFromBlogRuns(blogs.data?.data ?? [], nameOf);
    const videoItems = videos.isError ? [] : artifactsFromVideoRuns(videos.data ?? [], nameOf, workspaceOf);
    const imageItems = images.isError
      ? []
      : artifactsFromImages(images.data ?? [], blogs.data?.data ?? []);
    const merged = sortArtifacts([...articleItems, ...imageItems, ...videoItems]);
    const byKind =
      filter === "all" ? merged : merged.filter((item) => item.kind === filter);
    const q = searchQuery.trim().toLowerCase();
    if (!q) return byKind;
    return byKind.filter((item) =>
      [item.title, item.subtitle, item.meta]
        .filter(Boolean)
        .some((field) => field!.toLowerCase().includes(q))
    );
  }, [blogs.data, images.data, images.isError, videos.data, videos.isError, agents, filter, searchQuery]);

  const loading =
    blogs.isLoading ||
    ((filter === "all" || filter === "image") && images.isLoading) ||
    ((filter === "all" || filter === "video") && videos.isLoading);

  function setFilter(next: ArtifactFilter) {
    const params = new URLSearchParams(searchParams.toString());
    if (next === "all") params.delete("kind");
    else params.set("kind", next);
    const qs = params.toString();
    router.replace(qs ? `${pathname}?${qs}` : pathname, { scroll: false });
  }

  return (
    <div className="space-y-6 p-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-foreground">
            Outputs
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Articles and other work agents have produced. Open one to review it.
          </p>
        </div>
        {/* One way to make any output: an article, an image or a video. */}
        <details className="relative shrink-0">
          <summary className="inline-flex cursor-pointer list-none items-center gap-2 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90 [&::-webkit-details-marker]:hidden">
            <Plus className="h-4 w-4" aria-hidden />
            New output
            <ChevronDown className="h-3.5 w-3.5 opacity-80" aria-hidden />
          </summary>
          <div role="menu" className="absolute right-0 z-20 mt-1 w-52 rounded-lg border border-border bg-card p-1 shadow-card-hover">
            {[
              { label: "Article", icon: Newspaper, go: () => setIsCreateOpen(true) },
              { label: "Image", icon: ImageIcon, go: () => openRunDialog(builtinAgent("images")?.id ?? null) },
              { label: "Video", icon: Clapperboard, go: () => openRunDialog(builtinAgent("video_producer")?.id ?? null) },
            ].map(({ label, icon: Icon, go }) => (
              <button
                key={label}
                type="button"
                role="menuitem"
                onClick={(e) => {
                  (e.currentTarget.closest("details") as HTMLDetailsElement | null)?.removeAttribute("open");
                  go();
                }}
                className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left text-sm hover:bg-secondary"
              >
                <Icon className="h-4 w-4 text-muted-foreground" aria-hidden /> {label}
              </button>
            ))}
          </div>
        </details>
      </div>

      <div className="flex gap-1 border-b border-border">
        {(
          [
            { id: "all" as const, label: "All" },
            ...ARTIFACT_KINDS.map((k) => ({ id: k.id, label: k.label })),
          ] as const
        ).map((tab) => (
          <button
            key={tab.id}
            type="button"
            onClick={() => setFilter(tab.id)}
            className={cn(
              "border-b-2 px-4 py-2 text-sm font-medium transition-colors",
              filter === tab.id
                ? "border-primary text-foreground"
                : "border-transparent text-muted-foreground hover:text-foreground"
            )}
          >
            {tab.label}
          </button>
        ))}
      </div>

      <div className="relative max-w-md">
        <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
        <input
          type="search"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          placeholder="Search outputs…"
          className="w-full rounded-md border border-border bg-background py-2 pl-9 pr-3 text-sm text-foreground placeholder:text-muted-foreground"
        />
      </div>

      {loading && (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 6 }).map((_, i) => (
            <div key={i} className="h-40 animate-pulse rounded-xl bg-muted" />
          ))}
        </div>
      )}

      {blogs.isError && (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          Failed to load articles.
        </div>
      )}

      {!loading && !blogs.isError && items.length === 0 && (
        <div className="rounded-xl border border-dashed border-border py-16 text-center">
          {filter === "image" ? (
            <ImageIcon className="mx-auto h-10 w-10 text-muted-foreground/50" />
          ) : (
            <Archive className="mx-auto h-10 w-10 text-muted-foreground/50" />
          )}
          <p className="mt-3 text-sm text-muted-foreground">
            {searchQuery
              ? "No outputs match that search."
              : filter === "image"
                ? "No images yet."
                : filter === "article"
                  ? "No articles yet."
                  : filter === "video"
                    ? "No videos yet."
                    : "No outputs yet."}
          </p>
          {searchQuery && (
            <button type="button" onClick={() => setSearchQuery("")} className="mt-4 inline-flex items-center gap-1.5 rounded-md border border-border px-4 py-2 text-sm font-medium hover:bg-muted">
              Clear search
            </button>
          )}
          {!searchQuery && filter === "image" && (
            <Link href="/panel/task-manager?agent=images" className="mt-4 inline-flex items-center gap-1.5 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground hover:opacity-90">
              Generate an image
            </Link>
          )}
          {!searchQuery && filter === "video" && (
            <button
              type="button"
              onClick={() => openRunDialog(builtinAgent("video_producer")?.id ?? null)}
              className="mt-4 inline-flex items-center gap-1.5 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground hover:opacity-90"
            >
              Make a video
            </button>
          )}
          {!searchQuery && filter !== "image" && filter !== "video" && (
            <button
              type="button"
              onClick={() => setIsCreateOpen(true)}
              className="mt-4 inline-flex items-center gap-2 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90"
            >
              <Newspaper className="h-4 w-4" />
              Write your first article
            </button>
          )}
        </div>
      )}

      {!loading && items.length > 0 && (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {items.map((item) => (
            <ArtifactCard key={item.id} item={item} />
          ))}
        </div>
      )}

      <GenerateArticleDialog
        open={isCreateOpen}
        onClose={() => setIsCreateOpen(false)}
      />
    </div>
  );
}
