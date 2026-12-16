// Element ids of explorer rows, which tell assistive technology which row is
// active. They are handed out in order and remembered, so two rows can never
// share one, whatever their names are.
const rowIds = new Map<string, string>();

export function rowDomId(node: string): string {
  let id = rowIds.get(node);
  if (!id) {
    id = "row-" + rowIds.size;
    rowIds.set(node, id);
  }
  return id;
}
