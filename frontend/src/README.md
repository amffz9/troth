# The Troth window

This folder holds the window's source: Preact components in TypeScript, plus
style sheets. The window decides nothing. Every state, reason, refusal and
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
  connection list, names, open objects, details and warnings.
  It is the only module that writes them. The rules that keep old content from
  looking current are at its top.
- The `*Actions.ts` modules ask the core to do something. They use the reply for
  its error and for what to open next, and then ask `heldViews.ts` for a fresh
  fetch. They never write a held view themselves.
- `contact.ts` listens for core events and passes them to `heldViews.ts`. When
  the program does not answer, it says so above everything until all of it has
  been fetched again.
- `waits.ts` keeps the calls that have no answer yet. The window goes on
  meanwhile, and an answer never moves the open tab or the focus.
- The components read the state and draw it. They change it only by calling
  actions.

Three words have one meaning throughout. A **place** is a connection, one of its
databases, or an object in that. A **tab** belongs to one place, and only the
tabs of the place you are in are shown. A **step** is the one thing to do next
about something that is not as it should be.

## Files by subject

Each file says at its top what it is for; the small helpers are not listed here.

Start-up and plumbing:

- `main.tsx`: the entry point.
- `types.ts`: the shapes the core sends, mirroring `internal/api`.
- `bridge.ts`: `invoke` (one request, one reply), `invokeHeld` (the same, with
  a deadline, for calls that read no database) and `pollEvents`.
- `store.ts`, `heldViews.ts`, `contact.ts`, `waits.ts`: see above.
- `settings.ts` and `storage.ts`: what the window remembers, such as the theme.
- `updates.ts`: the check for a newer version, once a day at most; `aboutsettings.tsx`
  is the About section of the settings, which shows the build and that check.
- `layout.ts`: the sizes that the window computes with.

Tabs and the way back:

- `opentabs.ts`: opening, closing and moving between tabs. Each place has one
  preview tab, which the next object takes over unless it is kept.
- `trail.ts` and `reopen.ts`: Back, Forward, Ctrl+Tab and reopening.
- `navigation.ts` and `places.ts`: going to a place, and what it is called.

Actions, one subject each:

- `connectionActions.ts`: connect, disconnect and save; `connectionDraft.ts` is
  what the form holds, and `connectionSwatch.ts` suggests colour and letters.
  `connectionextras.tsx` holds the parts of the form that follow the engine
  (engine, file), the idle disconnect and the keeping of query texts.
- `certificateActions.ts`: accepting a changed server certificate.
- `databaseActions.ts`: accepting a database that became another one.
- `environments.ts`: choosing an environment, and asking before it gets looser.
- `nameActions.ts` and `objectActions.ts`: reading names, objects and sources.
- `allDetails.ts`: reading every detail of a database, and stopping that. How far
  it is comes with the database and stands in the status line.
- `lookupActions.ts`: Verify, details and search.
- `editorActions.ts`: the folders editors asked to use and the approved ones,
  and showing what an editor asks the window to show (`troth/openInTroth`).

Queries. The text is kept in the window; the session, the results and the
transaction are in the program:

- `queryActions.ts`: open a query, run and stop it, end its transaction.
- `savedQueries.ts`: keeps every text on disk, also of closed tabs.
- `querypage.tsx` with `querybar.tsx`, `allowquestion.tsx`, `queryoutput.tsx` and
  `resultgrid.tsx`: the page. `resultrows.ts` fetches rows in pages, as they are
  needed.
- `sqleditor.ts`: the text field, which is CodeMirror. It stands in a shadow root,
  because the window's content policy refuses the style element CodeMirror adds
  to a page; inside one it needs none. `editortheme.ts` is how it looks, and
  `sqlmarks.ts` colours the SQL and marks errors.
- `suggestions.tsx`: asks the program what can stand at the cursor and draws it;
  `suggestionwhy.tsx` is the panel that says why.
- `placepalette.tsx`: chooses a database for a query.
- `sqltext.ts` and `sqlnames.ts`: the words of a SQL text, and names written for one.

Words and text safety:

- `text.ts`: shows control and direction characters as visible escapes, and
  puts brackets around names that would be ambiguous in a list.
- `states.ts`: the one place that turns what the core reports into a word, a
  colour and a reason. Rows, tabs and bands all ask it. Nothing that is healthy
  has a word.
- `nextstep.ts` and `attention.ts`: the next step, and the list of all that
  needs a look.
- `ui.tsx`: small shared components. `T` is the only way database text reaches
  the page. `icons.tsx` has the icons.

What can be done:

- `menu.ts` and `menuview.tsx`: what a menu is, and how it is drawn.
- `connectionmenu.ts`, `databasemenu.ts`, `objectmenu.ts`, `partmenus.ts`,
  `explorermenu.ts`, `tabmenu.ts`, `sourcemenu.ts`, `querymenu.ts`, `trothmenu.ts`: what can be
  done with each thing. An entry that cannot run now says why.
- `commands.ts` makes the list of actions from those menus, so add an action to
  a menu and nowhere else. `palettebox.tsx` draws that list
  (`commandpalette.tsx`) and the search (`searchpalette.tsx`).
- `keys.ts` and `windowactions.ts`: the shortcuts of the whole window. The
  shortcut of one thing is in its menu.
- `focus.ts` moves the focus after a change of screen, and never takes it from
  a field the user is typing in.

The window, from the outside in:

- `app.tsx`: the layout, and which page belongs to which tab.
- `placerow.tsx` and `tabrow.tsx`: the two rows above the page.
- `tree.tsx`, `treerows.ts`, `treerow.tsx`, `treestate.ts`, `treekeys.ts`,
  `treefoot.tsx`: the explorer. `vlist.tsx` draws only the rows in view, and
  `splitter.tsx` is its border.
- `objectview.tsx` with `structure.tsx`, `sourceview.tsx` and `neighbours.tsx`:
  an open object.
- `overview.tsx`, `differentdatabase.tsx`, `attentionpage.tsx`,
  `certificatepage.tsx`, `verify.tsx`, `connectionform.tsx`, `settingspage.tsx`
  and `nothingopen.tsx`: the other pages.
  `editorsettings.tsx` is the Editors section of the settings, and
  `editornotice.tsx` the strip above the page while an editor waits.
- `page.tsx`, `bands.tsx` and `formfields.tsx`: what pages are made of.
- `details.tsx`, `messagelist.tsx`, `questionbar.tsx` and `statusline.tsx`:
  what stands around the page. Nothing in the window is a dialog that blocks it.

Styles: `styles.css` lists the files in `styles/`. `theme.css` names every
colour, type size and width, once for both themes. `base.css` and
`controls.css` hold what everything uses, and then there is one file for each
part of the window. Use a name from `theme.css` before adding a value.

## Tests

`frontend/tests` drives a headless Edge against the fake core, using
`npm test`. Each test sets up the scene, acts as a user would by keyboard or
click, and then checks what the user sees. `wire.mjs` lets a test hold, fail or
change single answers from the program; `scene.mjs` holds the steps tests share.
`node tests/screens.mjs <folder> [width]` takes pictures of every page.
