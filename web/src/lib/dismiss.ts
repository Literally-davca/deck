// Esc closes the topmost overlay; a click on its backdrop closes it too.
export interface DismissOptions {
  close: () => void;
  /** only Esc: drawers and panels have no backdrop to click */
  escOnly?: boolean;
  /** ask before throwing away something typed into a form */
  guard?: boolean;
}

const stack: Array<() => void> = [];

function onKey(e: KeyboardEvent) {
  // An open popover handles its own Esc.
  if (e.key !== "Escape" || !stack.length || document.querySelector(":popover-open")) return;
  e.preventDefault();
  e.stopPropagation();
  stack[stack.length - 1]();
}

export function dismiss(node: HTMLElement, options: DismissOptions | (() => void)) {
  let opts: DismissOptions = typeof options === "function" ? { close: options } : options;
  let typed = false;
  let pressedOutside = false;

  const attempt = () => {
    if (opts.guard && typed && !confirm("Discard what you filled in?")) return;
    opts.close();
  };
  const onInput = (e: Event) => {
    if (!(e.target as HTMLElement).hasAttribute("data-no-guard")) typed = true;
  };
  const onDown = (e: PointerEvent) => (pressedOutside = e.target === node);
  // Both ends on the backdrop, so selecting text and releasing outside doesn't close anything.
  const onClick = (e: MouseEvent) => {
    if (e.target === node && pressedOutside && !opts.escOnly) attempt();
    else if ((e.target as HTMLElement).closest?.(".btn-primary")) typed = false;
  };

  if (!stack.length) window.addEventListener("keydown", onKey, true);
  stack.push(attempt);
  node.addEventListener("input", onInput);
  node.addEventListener("pointerdown", onDown);
  node.addEventListener("click", onClick);

  return {
    update(next: DismissOptions | (() => void)) {
      opts = typeof next === "function" ? { close: next } : next;
    },
    destroy() {
      stack.splice(stack.indexOf(attempt), 1);
      if (!stack.length) window.removeEventListener("keydown", onKey, true);
      node.removeEventListener("input", onInput);
      node.removeEventListener("pointerdown", onDown);
      node.removeEventListener("click", onClick);
    },
  };
}
