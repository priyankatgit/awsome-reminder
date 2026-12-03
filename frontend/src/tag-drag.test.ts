import { describe, expect, it } from "vitest";
import { dropIndex, orderAfterDrop } from "./tag-drag";

describe("dropIndex", () => {
  const rows = [
    { top: 0, height: 40 },
    { top: 40, height: 40 },
    { top: 80, height: 40 },
  ];
  it("lands before the first row whose middle is below the pointer", () => {
    expect(dropIndex(rows, 5)).toBe(0);
    expect(dropIndex(rows, 25)).toBe(1);
    expect(dropIndex(rows, 65)).toBe(2);
  });
  it("lands at the end below the last middle", () => {
    expect(dropIndex(rows, 110)).toBe(3);
    expect(dropIndex([], 10)).toBe(0);
  });
});

describe("orderAfterDrop", () => {
  it("moves an item up inside its tag", () => {
    expect(orderAfterDrop(["a", "b", "c"], ["a", "b", "c"], "c", 0)).toEqual(["c", "a", "b"]);
  });
  it("moves an item down inside its tag", () => {
    expect(orderAfterDrop(["a", "b", "c"], ["a", "b", "c"], "a", 2)).toEqual(["b", "c", "a"]);
  });
  it("inserts an item from another tag", () => {
    expect(orderAfterDrop(["a", "b"], ["a", "b"], "x", 1)).toEqual(["a", "x", "b"]);
    expect(orderAfterDrop([], [], "x", 0)).toEqual(["x"]);
  });
  it("keeps hidden items where they are", () => {
    // "h" is in the tag but not shown (listed under Waiting on you).
    expect(orderAfterDrop(["a", "h", "b"], ["a", "b"], "x", 2)).toEqual(["a", "h", "b", "x"]);
    expect(orderAfterDrop(["a", "h", "b"], ["a", "b"], "x", 1)).toEqual(["a", "h", "x", "b"]);
  });
});
