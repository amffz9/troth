// Draws the open menu (menu.ts) and gives it its keys: the arrows move, Right
// and Left open and close a submenu, a letter goes to the next entry with it,
// Enter chooses and Escape closes.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "./icons";
import { closeMenu, type MenuHead, type MenuItem, type OpenMenu, runItem } from "./menu";
import type { State } from "./store";
import { Access, T } from "./ui";
import { shownKeys } from "./words";

export function MenuLayer(props: { appState: State }) {
  const { menu } = props.appState;
  useEffect(() => {
    if (!menu) return;
    const onPointerDown = (event: PointerEvent) => {
      if (menu.trigger?.contains(event.target as Node) && menu.trigger.matches("button")) return;
      if (!(event.target as Element).closest?.(".menu")) closeMenu();
    };
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("blur", closeMenu);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("blur", closeMenu);
    };
  }, [menu]);
  // Another menu is another element, so it starts at its first entry.
  return menu ? <MenuRoot key={`${menu.x},${menu.y},${menu.head?.title}`} menu={menu} /> : null;
}

function MenuRoot(props: { menu: OpenMenu }) {
  const { menu } = props;
  return (
    <MenuBox
      groups={menu.groups}
      head={menu.head}
      label={menu.head?.title ?? "Menu"}
      placeAt={(width, height) => ({
        left: clamp(menu.x, window.innerWidth - width),
        top: clamp(menu.y, window.innerHeight - height),
      })}
      onLeave={closeMenu}
    />
  );
}

/** Keeps a menu inside the window, with a little room at its edge. */
const clamp = (wanted: number, most: number) => Math.max(EDGE, Math.min(wanted, most - EDGE));
const EDGE = 4;

interface MenuBoxProps {
  groups: MenuItem[][];
  head?: MenuHead;
  label: string;
  placeAt: (width: number, height: number) => { left: number; top: number };
  /** Goes back to the menu this one came from, or closes it. */
  onLeave: () => void;
  isSubmenu?: boolean;
}

function MenuBox(props: MenuBoxProps) {
  const box = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState({ left: 0, top: 0 });
  const [opened, setOpened] = useState<MenuItem | null>(null);
  const entries = () =>
    [...(box.current?.querySelectorAll<HTMLElement>("[role^=menuitem]") ?? [])].filter(
      (entry) => entry.closest(".menu") === box.current,
    );
  useLayoutEffect(() => {
    const positionMenu = () => {
      const menu = box.current!;
      const top = (document.querySelector(".strips")?.getBoundingClientRect().bottom ?? 0) + EDGE;
      menu.style.maxHeight = Math.max(0, window.innerHeight - top - EDGE) + "px";
      const next = props.placeAt(menu.offsetWidth, menu.offsetHeight);
      setPosition({ ...next, top: Math.max(top, next.top) });
    };
    positionMenu();
    entries()[0]?.focus();
    window.addEventListener("resize", positionMenu);
    return () => window.removeEventListener("resize", positionMenu);
  }, []);

  const onKeyDown = (event: KeyboardEvent) => {
    const all = entries();
    const at = all.indexOf(document.activeElement as HTMLElement);
    const focusAt = (index: number) => all[(index + all.length) % all.length]?.focus();
    if (event.key === "ArrowDown") focusAt(at + 1);
    else if (event.key === "ArrowUp") focusAt(at - 1);
    else if (event.key === "Home") focusAt(0);
    else if (event.key === "End") focusAt(-1);
    else if (event.key === "ArrowLeft" && props.isSubmenu) props.onLeave();
    else if (event.key === "Escape") props.onLeave();
    else if (event.key === "Tab") closeMenu();
    else if (event.key.length === 1 && event.key !== " " && !event.ctrlKey && !event.metaKey) {
      const letter = event.key.toLowerCase();
      const after = [...all.slice(at + 1), ...all.slice(0, at + 1)];
      after.find((entry) => entry.textContent?.trim().toLowerCase().startsWith(letter))?.focus();
    } else return;
    event.preventDefault();
    event.stopPropagation();
  };

  return (
    <div
      ref={box}
      class="menu"
      role="menu"
      aria-label={props.label}
      style={{ left: `${position.left}px`, top: `${position.top}px` }}
      onKeyDown={onKeyDown}
      onContextMenu={(event) => event.preventDefault()}
    >
      {props.head && <Head head={props.head} />}
      {props.groups.map((group, i) => (
        <div role="group" key={i}>
          {group.map((item, j) => (
            <Entry
              key={j}
              item={item}
              isOpened={opened === item}
              onOpen={() => setOpened(item)}
              onClose={() => setOpened(null)}
            />
          ))}
        </div>
      ))}
    </div>
  );
}

function Head(props: { head: MenuHead }) {
  const { title, place, readOnly, tag } = props.head;
  return (
    <div class="menu-head">
      <b>
        <T text={title} />
      </b>
      {readOnly !== undefined && <Access readOnly={readOnly} tag={tag} inFull />}
      {place && (
        <span>
          <T text={place} />
        </span>
      )}
    </div>
  );
}

function Entry(props: { item: MenuItem; isOpened: boolean; onOpen: () => void; onClose: () => void }) {
  const { item, isOpened } = props;
  const hover = useRef<number | undefined>(undefined);
  const cancelHover = () => {
    window.clearTimeout(hover.current);
    hover.current = undefined;
  };
  useEffect(() => cancelHover, []);
  const button = useRef<HTMLButtonElement>(null);
  const off = item.off !== undefined;
  const open = () => (item.items && !off ? props.onOpen() : runItem(item));
  const role = item.choice ? (`menuitem${item.choice}` as const) : "menuitem";
  return (
    <>
      <button
        ref={button}
        type="button"
        role={role}
        tabIndex={-1}
        class={"menu-item" + (isOpened ? " opened" : "") + (item.icon === "trash" ? " destructive" : "")}
        aria-checked={item.choice ? !!item.on : undefined}
        aria-disabled={off || undefined}
        aria-haspopup={item.items ? "menu" : undefined}
        aria-expanded={item.items ? isOpened : undefined}
        onClick={open}
        onKeyDown={(event) => {
          if (event.key !== "ArrowRight" || !item.items || off) return;
          props.onOpen();
          event.preventDefault();
          event.stopPropagation();
        }}
        onPointerMove={(event) => {
          if (event.pointerType === "touch") return;
          if (hover.current !== undefined || isOpened) return;
          hover.current = window.setTimeout(() => {
            hover.current = undefined;
            if (!button.current?.matches(":hover")) return;
            button.current.focus({ preventScroll: true });
            if (item.items && !off) props.onOpen();
          }, 140);
        }}
        onPointerLeave={cancelHover}
        onFocus={() => {
          if (!isOpened) props.onClose(); // a submenu belongs to the entry that has the focus
        }}
      >
        <span class="tick">{item.on ? <Icon name="tick" /> : item.icon && <Icon name={item.icon} />}</span>
        <span class="menu-label">
          <T text={item.label} />
          {item.off && (
            <small>
              <T text={item.off} />
            </small>
          )}
        </span>
        {item.note && (
          <span class="menu-note">
            <T text={item.note} />
          </span>
        )}
        {item.keys && <kbd>{shownKeys(item.keys)}</kbd>}
        {item.items && <Icon name="right" />}
      </button>
      {isOpened && (
        <MenuBox
          isSubmenu
          groups={[item.items!]}
          label={item.label}
          placeAt={(width, height) => {
            const entry = button.current!.getBoundingClientRect();
            const fitsRight = entry.right + width + EDGE <= window.innerWidth;
            return {
              left: fitsRight ? entry.right : Math.max(EDGE, entry.left - width),
              top: clamp(entry.top, window.innerHeight - height),
            };
          }}
          onLeave={() => {
            props.onClose();
            button.current?.focus();
          }}
        />
      )}
    </>
  );
}
