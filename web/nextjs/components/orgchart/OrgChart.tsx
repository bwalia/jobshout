"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import ReactFlow, {
  Background,
  Controls,
  MiniMap,
  addEdge,
  useNodesState,
  useEdgesState,
  type Connection,
  type Edge,
  type EdgeChange,
  type Node,
  type NodeTypes,
  type ReactFlowInstance,
} from "reactflow";
import "reactflow/dist/style.css";
import { useRouter } from "next/navigation";
import { agentHref } from "@/lib/agents/links";

import { AgentNode } from "@/components/orgchart/AgentNode";
import { useOrgChart } from "@/lib/hooks/useOrgChart";
import type { Agent } from "@/lib/types/agent";

// Register the custom node type so React Flow can render it
const nodeTypes: NodeTypes = {
  agentNode: AgentNode,
};

// ---------------------------------------------------------------------------
// Internal save-status indicator
// ---------------------------------------------------------------------------

interface SaveStatusProps {
  isSaving: boolean;
  dirty: boolean;
}

function SaveStatus({ isSaving, dirty }: SaveStatusProps) {
  return (
    <span className={dirty && !isSaving ? "text-xs font-medium text-foreground" : "text-xs text-muted-foreground"}>
      {isSaving ? "Saving…" : dirty ? "Unsaved changes" : "All changes saved"}
    </span>
  );
}

// ---------------------------------------------------------------------------
// OrgChart
// ---------------------------------------------------------------------------

interface OrgChartProps {
  /** List of agents already fetched by the parent page */
  agents: Agent[];
}

/**
 * Full-screen React Flow canvas for the organisation chart.
 *
 * Features:
 * - Automatic Dagre layout on first render
 * - Drag-to-connect creates a new reporting-line edge
 * - Delete an edge to remove the reporting line
 * - "Save" button persists the current edge set via PUT /organizations/{orgId}/chart
 */
export function OrgChart({ agents: _agents }: OrgChartProps) {
  const { initialNodes, initialEdges, isSaving, saveChart } = useOrgChart();

  const [nodes, setNodes, onNodesChange] = useNodesState(initialNodes);
  const [edges, setEdges, onEdgesChange] = useEdgesState(initialEdges);
  // True from the first reporting-line edit until a save succeeds. Only edges
  // are persisted, so moving nodes around does not count.
  const [dirty, setDirty] = useState(false);

  // useNodesState is plain useState underneath, so it ignores later values of
  // initialNodes — e.g. the fresh layout after a save invalidates the agents
  // query. Re-initialise on a real content change only (the hook rebuilds the
  // arrays every fetch), so a user's un-saved edges are never wiped by a
  // re-render that carries the same data.
  const chartSignature = useMemo(
    () =>
      JSON.stringify({
        nodes: initialNodes.map((n) => ({
          id: n.id,
          name: n.data.agent.name,
          role: n.data.agent.role,
          status: n.data.agent.status,
          manager: n.data.agent.manager_id,
        })),
        edges: initialEdges.map((e) => e.id),
      }),
    [initialNodes, initialEdges]
  );
  const appliedSignature = useRef(chartSignature);
  const flow = useRef<ReactFlowInstance | null>(null);
  // A refetch while edits are pending (an agent's status changed, say) must
  // not wipe them; it is applied once they are saved.
  useEffect(() => {
    if (dirty || appliedSignature.current === chartSignature) return;
    appliedSignature.current = chartSignature;
    setNodes(initialNodes);
    setEdges(initialEdges);
    // fitView on <ReactFlow> only acts on mount, before the agents load.
    requestAnimationFrame(() => flow.current?.fitView({ padding: 0.2 }));
  }, [dirty, chartSignature, initialNodes, initialEdges, setNodes, setEdges]);

  // Called when the user drags a connection between two Handles
  const onConnect = useCallback(
    (connection: Connection) => {
      setDirty(true);
      setEdges((currentEdges) =>
        addEdge(
          {
            ...connection,
            type: "smoothstep",
            id: `${connection.source}->${connection.target}`,
          },
          currentEdges
        )
      );
    },
    [setEdges]
  );

  // Selection changes also arrive here; only a removal is an edit.
  const handleEdgesChange = useCallback(
    (changes: EdgeChange[]) => {
      if (changes.some((c) => c.type === "remove")) setDirty(true);
      onEdgesChange(changes);
    },
    [onEdgesChange]
  );

  // Called when the user selects an edge and presses Delete / Backspace
  const onEdgesDelete = useCallback(
    (deletedEdges: Edge[]) => {
      // React Flow's built-in delete behaviour handles removing the edges from
      // state; we only need to handle any side-effect logic here if required.
      // The edges state is already updated by ReactFlow before this callback fires.
      void deletedEdges;
    },
    []
  );

  // A click on a node opens that agent; dragging it still moves it, and
  // dragging from its handles still connects it. React Flow can report a click
  // at the end of a drag, so a click that ends a drag is ignored.
  const router = useRouter();
  const dragged = useRef(false);
  const onNodeDragStart = useCallback(() => {
    dragged.current = true;
  }, []);
  const onNodeDragStop = useCallback(() => {
    window.setTimeout(() => {
      dragged.current = false;
    }, 0);
  }, []);
  const onNodeClick = useCallback(
    (_: React.MouseEvent, node: Node) => {
      if (dragged.current) return;
      if (dirty && !confirm("You have unsaved changes to the org chart. Leave without saving?")) return;
      router.push(agentHref(node.id));
    },
    [router, dirty]
  );

  function handleSave() {
    saveChart(edges, () => setDirty(false));
  }

  return (
    <div className="relative h-full w-full rounded-xl border border-border bg-background">
      {/* Toolbar */}
      <div className="absolute left-4 top-4 z-10 flex items-center gap-3">
        <button
          type="button"
          onClick={handleSave}
          // Nothing to save until a reporting line changes.
          disabled={isSaving || !dirty}
          title={!dirty && !isSaving ? "No unsaved changes" : undefined}
          className="inline-flex h-9 items-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90 disabled:pointer-events-none disabled:opacity-50"
        >
          {isSaving ? (
            <>
              <svg
                className="h-4 w-4 animate-spin"
                xmlns="http://www.w3.org/2000/svg"
                fill="none"
                viewBox="0 0 24 24"
              >
                <circle
                  className="opacity-25"
                  cx="12"
                  cy="12"
                  r="10"
                  stroke="currentColor"
                  strokeWidth="4"
                />
                <path
                  className="opacity-75"
                  fill="currentColor"
                  d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"
                />
              </svg>
              Saving…
            </>
          ) : (
            "Save"
          )}
        </button>
        <SaveStatus isSaving={isSaving} dirty={dirty} />
      </div>

      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        onNodesChange={onNodesChange}
        onEdgesChange={handleEdgesChange}
        onConnect={onConnect}
        onEdgesDelete={onEdgesDelete}
        onNodeClick={onNodeClick}
        onNodeDragStart={onNodeDragStart}
        onNodeDragStop={onNodeDragStop}
        deleteKeyCode="Delete"
        onInit={(instance) => {
          flow.current = instance;
        }}
        fitView
        fitViewOptions={{ padding: 0.2 }}
        className="rounded-xl"
      >
        {/* Dotted background grid */}
        <Background gap={20} size={1} color="hsl(var(--border))" />
        {/* Zoom / pan controls */}
        <Controls className="[&>button]:border-border [&>button]:bg-card [&>button]:text-foreground" />
        {/* Mini-map overview */}
        <MiniMap
          nodeColor="hsl(var(--primary))"
          maskColor="hsl(var(--background) / 0.8)"
          className="!rounded-lg !border !border-border"
        />
      </ReactFlow>
    </div>
  );
}
