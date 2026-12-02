import { useQuery } from "@tanstack/react-query";
import { api, type Schemas } from "../api/client";

type Node = Schemas["Node"];

/** Asking stops here; a console with more nodes than this needs a search, not a list. */
const MAX_PAGES = 10;

async function allNodes(signal: AbortSignal): Promise<Node[]> {
  const nodes: Node[] = [];
  let cursor: string | null | undefined;
  for (let page = 0; page < MAX_PAGES; page++) {
    const res = await api.get<Schemas["NodePage"]>("/nodes", { query: { page_size: 100, cursor }, signal });
    nodes.push(...res.items);
    cursor = res.next_cursor;
    if (!cursor) break;
  }
  return nodes;
}

/** Every node, for choosing one in a form or a filter. Not asked for when the admin may not read nodes. */
export function useNodes(enabled: boolean) {
  return useQuery({ queryKey: ["/nodes", "all"], queryFn: ({ signal }) => allNodes(signal), enabled });
}
