import { Profiler, ProfilerOnRenderCallback, ReactElement, ReactNode } from "react";
import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Card, ColumnWithCards } from "@/lib/api";
import { resetCardRenderCounts, totalCardRenders } from "@/lib/renderStats";
import { BoardCard } from "../BoardCard";
import { BoardColumn } from "../BoardColumn";
import { VirtualizedCardList } from "../VirtualizedCardList";

const COLUMN_COUNT = 5;
const CARDS_PER_COLUMN = 100; // 500 cards

const noop = (..._args: unknown[]) => {};

const nameById = new Map([
  ["agent-1", "Ada Agent"],
  ["agent-2", "Grace Hopper"],
  ["agent-3", "Alan Turing"],
]);

function makeColumns(): ColumnWithCards[] {
  return Array.from({ length: COLUMN_COUNT }, (_, columnIndex) => {
    const cards: Card[] = Array.from({ length: CARDS_PER_COLUMN }, (_, cardIndex) => {
      const number = columnIndex * CARDS_PER_COLUMN + cardIndex + 1;
      return {
        id: `card-${number}`,
        number,
        title: `Task ${number} with a reasonably long title for the board`,
        type_key: number % 7 === 0 ? "bug" : "task",
        state_key: `state-${columnIndex}`,
        priority: ["low", "medium", "high"][number % 3],
        tags: number % 4 === 0 ? ["perf", "board"] : ["board"],
        assignee_ids: number % 3 === 0 ? ["agent-1"] : number % 5 === 0 ? ["agent-2", "agent-3"] : [],
        version: 1,
      };
    });
    return {
      column: { key: `state-${columnIndex}`, label: `Column ${columnIndex}`, state_keys: [`state-${columnIndex}`] },
      cards,
      wip_usage: cards.length,
      wip_limit: null,
      over_limit: false,
    };
  });
}

function updateOneCard(columns: ColumnWithCards[], revision: number): ColumnWithCards[] {
  return columns.map((column) => ({
    ...column,
    cards: column.cards.map((card) =>
      card.id === "card-1" ? { ...card, title: `Renamed by another agent (${revision})` } : card,
    ),
  }));
}

function median(values: number[]): number {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)];
}

/**
 * The pre-optimization wiring: no virtualization and fresh inline props on
 * every render, which defeats any memoization on the card.
 */
function LegacyBoard({ columns }: { columns: ColumnWithCards[] }) {
  const names = new Map(nameById);
  return (
    <div className="flex h-full gap-4">
      {columns.map((column) => (
        <BoardColumn
          key={column.column.key}
          column={column}
          dragOver={false}
          onDragOver={noop}
          onDragLeave={noop}
          onDrop={noop}
        >
          {column.cards.map((card) => (
            <BoardCard
              key={card.id}
              card={card}
              nameById={names}
              dragging={false}
              onOpen={(cardId) => noop(cardId)}
              onDragStart={noop}
              onDragEnd={noop}
              onKeyboardMove={noop}
              onCancel={noop} onQuickEdit={noop}
            />
          ))}
        </BoardColumn>
      ))}
    </div>
  );
}

/** The optimized wiring: memoized cards inside windowed columns. */
function OptimizedBoard({ columns }: { columns: ColumnWithCards[] }) {
  return (
    <div className="flex h-full gap-4">
      {columns.map((column) => (
        <BoardColumn
          key={column.column.key}
          column={column}
          dragOver={false}
          onDragOver={noop}
          onDragLeave={noop}
          onDrop={noop}
        >
          <VirtualizedCardList
            items={column.cards}
            itemKey={(card) => card.id}
            renderItem={(card) => (
              <BoardCard
                card={card}
                nameById={nameById}
                dragging={false}
                onOpen={noop}
                onDragStart={noop}
                onDragEnd={noop}
                onKeyboardMove={noop}
                onCancel={noop} onQuickEdit={noop}
              />
            )}
            label={`${column.column.label} cards`}
            estimateSize={104}
            threshold={20}
            fallbackViewportHeight={600}
          />
        </BoardColumn>
      ))}
    </div>
  );
}

interface ProfilerMetrics {
  commits: number;
  commitMs: number;
}

function createProfiler() {
  const metrics: ProfilerMetrics = { commits: 0, commitMs: 0 };
  const onRender: ProfilerOnRenderCallback = (_id, _phase, actualDuration) => {
    metrics.commits += 1;
    metrics.commitMs += actualDuration;
  };
  return {
    metrics,
    reset: () => {
      metrics.commits = 0;
      metrics.commitMs = 0;
    },
    wrap: (element: ReactNode): ReactElement => (
      <Profiler id="board-benchmark" onRender={onRender}>
        {element}
      </Profiler>
    ),
  };
}

interface Measurement {
  commitMs: number;
  commits: number;
  domCards: number;
  cardRenders: number;
}

function measureMount(wrap: (element: ReactNode) => ReactElement, element: ReactNode, metrics: ProfilerMetrics) {
  resetCardRenderCounts();
  const view = render(wrap(element));
  const result: Measurement = {
    commitMs: metrics.commitMs,
    commits: metrics.commits,
    domCards: document.querySelectorAll("[data-card-id]").length,
    cardRenders: totalCardRenders(),
  };
  return { view, result };
}

function measureUpdate(
  view: ReturnType<typeof render>,
  wrap: (element: ReactNode) => ReactElement,
  element: ReactNode,
  metrics: ProfilerMetrics,
  reset: () => void,
) {
  resetCardRenderCounts();
  reset();
  view.rerender(wrap(element));
  return {
    commitMs: metrics.commitMs,
    commits: metrics.commits,
    domCards: document.querySelectorAll("[data-card-id]").length,
    cardRenders: totalCardRenders(),
  } satisfies Measurement;
}

describe("board performance on 500 cards", () => {
  it("virtualizes and memoizes: measured before/after", () => {
    const columns = makeColumns();
    const SAMPLES = 3;

    // --- before: full list, unstable props ---------------------------------
    const legacyProfiler = createProfiler();
    const legacyMount = measureMount(
      legacyProfiler.wrap,
      <LegacyBoard columns={columns} />,
      legacyProfiler.metrics,
    );
    const legacyUpdates = Array.from({ length: SAMPLES }, (_, revision) =>
      measureUpdate(
        legacyMount.view,
        legacyProfiler.wrap,
        <LegacyBoard columns={updateOneCard(columns, revision)} />,
        legacyProfiler.metrics,
        legacyProfiler.reset,
      ),
    );
    legacyMount.view.unmount();

    // --- after: virtualized columns, memoized cards ------------------------
    const optimizedProfiler = createProfiler();
    const optimizedMount = measureMount(
      optimizedProfiler.wrap,
      <OptimizedBoard columns={columns} />,
      optimizedProfiler.metrics,
    );
    const optimizedUpdates = Array.from({ length: SAMPLES }, (_, revision) =>
      measureUpdate(
        optimizedMount.view,
        optimizedProfiler.wrap,
        <OptimizedBoard columns={updateOneCard(columns, revision)} />,
        optimizedProfiler.metrics,
        optimizedProfiler.reset,
      ),
    );
    optimizedMount.view.unmount();

    const legacyUpdate = {
      commitMs: median(legacyUpdates.map((sample) => sample.commitMs)),
      cardRenders: Math.max(...legacyUpdates.map((sample) => sample.cardRenders)),
    };
    const optimizedUpdate = {
      commitMs: median(optimizedUpdates.map((sample) => sample.commitMs)),
      cardRenders: Math.max(...optimizedUpdates.map((sample) => sample.cardRenders)),
    };

    const rows = [
      {
        scenario: "before (full list, inline props)",
        mountMs: legacyMount.result.commitMs,
        domCards: legacyMount.result.domCards,
        updateMs: legacyUpdate.commitMs,
        updateRenders: legacyUpdate.cardRenders,
      },
      {
        scenario: "after (virtualized + memoized)",
        mountMs: optimizedMount.result.commitMs,
        domCards: optimizedMount.result.domCards,
        updateMs: optimizedUpdate.commitMs,
        updateRenders: optimizedUpdate.cardRenders,
      },
    ];
    console.log("Board performance benchmark: 500 cards across 5 columns (median of 3 updates)");
    console.table(rows);

    // Virtualization: only a window of the 500 cards is in the DOM.
    expect(legacyMount.result.domCards).toBe(COLUMN_COUNT * CARDS_PER_COLUMN);
    expect(optimizedMount.result.domCards).toBeGreaterThan(0);
    expect(optimizedMount.result.domCards).toBeLessThan(100);

    // Memoization: one changed card must not re-render the other 499.
    expect(legacyUpdate.cardRenders).toBeGreaterThanOrEqual(COLUMN_COUNT * CARDS_PER_COLUMN - 1);
    expect(optimizedUpdate.cardRenders).toBeLessThanOrEqual(2);

    // The optimized path is measurably cheaper on the same machine/data.
    expect(optimizedMount.result.commitMs).toBeLessThan(legacyMount.result.commitMs);
    expect(optimizedUpdate.commitMs).toBeLessThan(legacyUpdate.commitMs);
  });
});
