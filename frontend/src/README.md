# The Troth window

This folder holds the window's source: Preact components in TypeScript, plus one
stylesheet. The window decides nothing. Every state word, reason, refusal and
"known / stale / missing" mark arrives from the core (through `internal/shell`)
and is drawn as given. The window only keeps what it was last sent, so that it
can draw it.

`frontend/dist` is built from these files and is minified, so do not review it.
Run `npm run check:dist` in `frontend`. It rebuilds dist and fails if the result
differs from the committed files.

## How it fits together

- `bridge.ts` sends each request to the Go program and receives core events.
- `store.ts` holds the state. Whoever changes it calls `changed()`, which
  redraws once for all changes made together.
- `heldViews.ts` owns what the core holds in memory and the window shows: the
  connection list, names, open objects, approval panels, details and warnings.
  It is the only module that writes them. The rules that keep old content from
  looking current are at its top.
- The `*Actions.ts` modules ask the core to do something. They use the reply for
  its error and for what to open next, and then ask `heldViews.ts` for a fresh
  fetch. They never write a held view themselves.
- `contact.ts` listens for core events and passes them to `heldViews.ts`. When
  the program does not answer, it says so in a banner until everything has been
  fetched again.
- The components read the state and draw it. They change it only by calling
  actions.

## Files in reading order

Start-up and plumbing:

1. `main.tsx`: the entry point.
2. `types.ts`: the shapes the core sends, mirroring `internal/api`.
3. `bridge.ts`: `invoke` (one request, one reply), `invokeHeld` (the same, with
   a deadline, for calls that read no database) and `pollEvents`.
4. `store.ts`: the state, tab types, ids, and opening and closing tabs.
5. `heldViews.ts`: fetching, retrying and dropping held views.
6. `contact.ts`: the first load, core events, and losing contact.

Actions, one subject each:

7. `connectionActions.ts`: connect, disconnect, and the connection form;
   `connectionSwatch.ts` suggests its colour and glyph.
8. `certificateActions.ts`: accepting a changed server certificate.
9. `nameActions.ts`: expanding a database and loading its names.
10. `objectActions.ts`: opening an object and its source.
11. `approvalSelection.ts`, then `approvalActions.ts`: which evidence the user
    selected, then approving it and setting environments.
12. `lookupActions.ts`: verify, details and search.

Words and text safety:

13. `text.ts`: shows control and direction characters as visible escapes, and
    puts brackets around names that would be ambiguous in a list.
14. `words.ts`: one word and one glyph for every state.
15. `ui.tsx`: small shared components. `T` is the only way database text reaches
    the page.

The window, from the outside in:

16. `app.tsx`: the layout, context bar, welcome text and status line.
17. `keys.ts` and `commands.ts`: the keyboard shortcuts and the command list.
    `focus.ts` moves the focus after a change of screen, and never takes it from
    a field the user is typing in.
18. `splitter.tsx`: the explorer's draggable border, which also works by keyboard.
19. `treerows.ts`, then `tree.tsx`: the explorer's rows, then how they are drawn.
    `tableParts.ts` says which objects belong to their table.
20. `vlist.tsx`: draws only the rows in view; `domids.ts` gives each row its
    element id.
21. `tabs.tsx`: the tab strip.
22. `objectview.tsx`, `structure.tsx` and `sourceview.tsx`: an open object.
23. `approval.tsx`: the approval panel.
24. `connectionform.tsx`, `certificatepanel.tsx` and `verify.tsx`: the other
    tabs.
25. `details.tsx`: the details panel.
26. `palettes.tsx`: the search and command palettes.
27. `styles.css` lists the files in `styles/`. `theme.css` names the colours and
    sizes, `base.css` styles plain elements, `shared.css` holds what several
    screens use, and then there is one file per screen. Look in `shared.css`
    before adding a rule: buttons, state words, tags, banners, tables, fields,
    panel heads and small headings are there. `quiet`, `small` and `pad` are
    for muted text, small text and padding.

## Tests

`frontend/tests` drives a headless Edge against the fake core, using
`npm test`. Each test sets up the scene, acts as a user would by keyboard or
click, and then checks what the user sees. `wire.mjs` lets a test hold, fail or
change single answers from the program; `scene.mjs` holds the steps tests share.
