// Drag & drop in the List view's tag sections: reorder a task inside its
// tag, or drop it into another tag's section to move it there. The pure
// helpers here decide where a drop lands; list.ts wires the events.

/** Where a drop at clientY lands: the index of the first row whose middle is below it (rows.length: the end). */
export function dropIndex(rows: { top: number; height: number }[], y: number): number {
  const i = rows.findIndex((r) => y < r.top + r.height / 2);
  return i === -1 ? rows.length : i;
}

/**
 * The target tag's item IDs, top to bottom, after the drop. all is every
 * item of the tag (some may not be shown), visible the rows shown, both
 * without the dragged item's own row taken into account; index is the
 * dropIndex among visible (dragged row left out). The item goes just before
 * the visible row it was dropped on, or right after the last visible row.
 */
export function orderAfterDrop(all: string[], visible: string[], dragged: string, index: number): string[] {
  const list = all.filter((id) => id !== dragged);
  const shown = visible.filter((id) => id !== dragged);
  const anchor = shown[index];
  if (anchor !== undefined && list.includes(anchor)) {
    list.splice(list.indexOf(anchor), 0, dragged);
    return list;
  }
  const last = shown[shown.length - 1];
  const at = last !== undefined && list.includes(last) ? list.indexOf(last) + 1 : list.length;
  list.splice(at, 0, dragged);
  return list;
}
