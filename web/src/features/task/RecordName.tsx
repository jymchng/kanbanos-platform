import { useQuery } from "@tanstack/react-query";
import { getBoard, getHierarchyNode, getTask } from "@/lib/api";

const LOADERS = {
  card: async (id: string, signal: AbortSignal) => {
    const card = await getTask(id, signal);
    return `#${card.number} ${card.title}`;
  },
  board: async (id: string, signal: AbortSignal) => (await getBoard(id, signal)).name,
  node: async (id: string, signal: AbortSignal) => (await getHierarchyNode(id, signal)).name,
};

/** The name of a record that is known by its id only. */
export function RecordName({ kind, id }: { kind: keyof typeof LOADERS; id?: string | null }) {
  const name = useQuery({
    queryKey: ["record-name", kind, id],
    queryFn: ({ signal }) => LOADERS[kind](id as string, signal),
    enabled: Boolean(id),
    staleTime: 60_000,
  });
  if (!id) return <>None</>;
  if (name.data) return <span title={name.data}>{name.data}</span>;
  return <>{name.isError ? "Not available to you" : "Loading…"}</>;
}
