// Moving the focus after a change of screen. The new element exists only once
// the window has drawn, so the focus moves a little later, and on a busy
// machine that can be much later. By then the user may be typing somewhere
// else, for example a password, and the rest of it must not land in another
// field in plain sight. Or they may have reached a button, and the Enter meant
// for it must not go nowhere. So the focus is never taken from a field the user
// has begun to use meanwhile, nor from a button they moved to, which a screen reader
// does without any key. Every delayed focus move goes through focusSoon.

/** Counts clicks, keys and typing, to tell whether the user did anything since. */
let userActions = 0;
for (const action of ["pointerdown", "keydown", "input"]) {
  window.addEventListener(action, () => userActions++, { capture: true });
}

/**
 * Focuses the chosen element after the window has drawn `frames` times. The
 * element is chosen at that moment; choosing none leaves the focus alone.
 */
export function focusSoon(choose: () => HTMLElement | null | undefined, frames = 1) {
  const actionsBefore = userActions;
  const focusedBefore = document.activeElement;
  const afterFrames = (left: number) => {
    if (left > 0) {
      requestAnimationFrame(() => afterFrames(left - 1));
      return;
    }
    const focused = document.activeElement;
    const movedToControl =
      focused !== focusedBefore && !!focused?.matches('button,[role="separator"],input[type="radio"]');
    const inUse = movedToControl || (userActions !== actionsBefore && isField(focused));
    if (!inUse) choose()?.focus();
  };
  afterFrames(frames);
}

/** A custom field, such as the text of a query, says with data-field that it is one. */
const isField = (element: Element | null) => !!element?.matches("input, select, textarea, [data-field]");
