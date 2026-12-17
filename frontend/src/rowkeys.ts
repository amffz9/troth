// The keys of a row of tabs or choices, of which only one is a stop for Tab.

/** Where an arrow key, Home or End leads in a row, or undefined for any other key. */
export function moveInRow(key: string, at: number, count: number): number | undefined {
  switch (key) {
    case "ArrowRight":
    case "ArrowDown":
      return (at + 1) % count;
    case "ArrowLeft":
    case "ArrowUp":
      return (at - 1 + count) % count;
    case "Home":
      return 0;
    case "End":
      return count - 1;
    default:
      return undefined;
  }
}
