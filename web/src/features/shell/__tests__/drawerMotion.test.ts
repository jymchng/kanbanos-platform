import { afterEach, describe, expect, it } from "vitest";
import { currentTextDirection, drawerEnterOffset } from "../drawerMotion";

describe("drawer motion direction", () => {
  afterEach(() => {
    document.documentElement.dir = "";
    document.body.dir = "";
  });

  it("mirrors the entrance offset in RTL", () => {
    expect(drawerEnterOffset("ltr")).toBe("-8px");
    expect(drawerEnterOffset("rtl")).toBe("8px");
    expect(drawerEnterOffset("rtl")).not.toBe(drawerEnterOffset("ltr"));
  });

  it("reads the document direction", () => {
    expect(currentTextDirection()).toBe("ltr");
    document.documentElement.dir = "rtl";
    expect(currentTextDirection()).toBe("rtl");
  });
});
