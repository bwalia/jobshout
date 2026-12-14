import dagre from "@dagrejs/dagre";
import type { Node, Edge } from "reactflow";

/** Width and height used for every agent node in the layout algorithm */
const NODE_WIDTH = 220;
const NODE_HEIGHT = 90;

/**
 * Applies a Dagre hierarchical layout to the provided React Flow nodes and
 * edges, returning a new nodes array with computed `position.x` / `position.y`
 * values.  The original `nodes` and `edges` arrays are not mutated.
 *
 * @param nodes - React Flow node array (without positions)
 * @param edges - React Flow edge array describing reporting lines
 * @param direction - 'TB' (top-to-bottom) or 'LR' (left-to-right); defaults to 'TB'
 */
export function applyDagreLayout(
  nodes: Node[],
  edges: Edge[],
  direction: "TB" | "LR" = "TB"
): Node[] {
  // Agents with no reporting line would each be a root of their own, and
  // Dagre puts all roots on one rank: 31 agents in a single line, too small
  // to read once fitted. They go in a grid under the hierarchy instead.
  const linked = new Set(edges.flatMap((e) => [e.source, e.target]));
  const tree = nodes.filter((n) => linked.has(n.id));
  const loose = nodes.filter((n) => !linked.has(n.id));
  const laidOut = layoutTree(tree, edges, direction);
  const bottom = laidOut.reduce((y, n) => Math.max(y, n.position.y + NODE_HEIGHT), 0);
  const cols = Math.max(1, Math.min(6, Math.ceil(Math.sqrt(loose.length * 1.5))));
  const top = laidOut.length > 0 ? bottom + 120 : 0;
  const grid = loose.map((node, i) => ({
    ...node,
    position: {
      x: (i % cols) * (NODE_WIDTH + 40),
      y: top + Math.floor(i / cols) * (NODE_HEIGHT + 40),
    },
  }));
  // Keep the caller's order.
  const byId = new Map([...laidOut, ...grid].map((n) => [n.id, n]));
  return nodes.map((n) => byId.get(n.id)!);
}

/** Dagre hierarchy for the agents that have reporting lines. */
function layoutTree(nodes: Node[], edges: Edge[], direction: "TB" | "LR"): Node[] {
  if (nodes.length === 0) return [];
  // Create a fresh directed graph for each layout pass to avoid stale state
  const graph = new dagre.graphlib.Graph();
  graph.setDefaultEdgeLabel(() => ({}));
  graph.setGraph({
    rankdir: direction,
    // Extra space between sibling nodes and between ranks (levels)
    nodesep: 60,
    ranksep: 80,
  });

  // Register every node with its display dimensions
  nodes.forEach((node) => {
    graph.setNode(node.id, { width: NODE_WIDTH, height: NODE_HEIGHT });
  });

  // Register every reporting-line edge
  edges.forEach((edge) => {
    graph.setEdge(edge.source, edge.target);
  });

  // Run the Dagre layout algorithm
  dagre.layout(graph);

  // Map computed positions back onto a copy of each node
  return nodes.map((node) => {
    const dagreNode = graph.node(node.id);

    return {
      ...node,
      // Dagre positions use the node centre; React Flow uses the top-left corner
      position: {
        x: dagreNode.x - NODE_WIDTH / 2,
        y: dagreNode.y - NODE_HEIGHT / 2,
      },
    };
  });
}
