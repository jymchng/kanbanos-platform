import { afterEach } from "vitest";
import { cleanup, configure } from "@testing-library/react";

// The default of 1 s is too short for lazy pages and searches on a busy machine.
configure({ asyncUtilTimeout: 5000 });

afterEach(() => cleanup());

// jsdom has no ResizeObserver. The virtualized list falls back to estimated
// sizes when measurement is unavailable, which is exactly what we want here.
class ResizeObserverStub implements ResizeObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

if (typeof globalThis.ResizeObserver === "undefined") {
  globalThis.ResizeObserver = ResizeObserverStub;
}
