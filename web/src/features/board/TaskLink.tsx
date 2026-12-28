import { useEffect, useRef, type ReactNode, type RefObject } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { withDrawerTask } from "./boardTaskParam";

const linkOf = (taskId: string) => document.getElementById(`task-link-${taskId}`);

/** A card title in a list: a click opens the drawer, a modified click a new tab. */
export function TaskLink({
  taskId,
  onOpen,
  className,
  children,
}: {
  taskId: string;
  onOpen: () => void;
  className: string;
  children: ReactNode;
}) {
  const [searchParams] = useSearchParams();
  return (
    <Link
      id={`task-link-${taskId}`}
      to={{ search: withDrawerTask(searchParams, taskId).toString() }}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onOpen();
      }}
      dir="auto"
      className={`truncate rounded focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 ${className}`}
    >
      {children}
    </Link>
  );
}

const NO_IDS: string[] = [];

/**
 * When the drawer closes, focuses the open card's link by id: a refetch may
 * have replaced the element that opened it. With `ids`, the cards in list
 * order, a card that left the list hands focus to the one now in its place, or
 * to `emptyRef` when none is left. That also holds when the refetch that drops
 * the card arrives after the drawer closed.
 */
export function useReturnFocusToTaskLink(
  openId: string | null,
  ids: string[] = NO_IDS,
  emptyRef?: RefObject<HTMLElement | null>,
) {
  const last = useRef<{ id: string; index: number; open: boolean } | null>(null);
  useEffect(() => {
    const previous = last.current;
    const id = openId ?? previous?.id;
    if (!id) return;
    const index = ids.indexOf(id);
    const current = {
      id,
      index: index < 0 && previous?.id === id ? previous.index : index,
      open: openId !== null,
    };
    last.current = current;
    if (openId) return;

    const link = linkOf(id);
    if (link) {
      if (previous?.open) link.focus();
      return;
    }
    last.current = null;
    const focusLost = !document.activeElement || document.activeElement === document.body;
    if (!previous?.open && !focusLost) return;
    const neighbour = ids[Math.min(Math.max(current.index, 0), ids.length - 1)];
    (neighbour ? linkOf(neighbour) : emptyRef?.current)?.focus();
  }, [openId, ids, emptyRef]);
}
