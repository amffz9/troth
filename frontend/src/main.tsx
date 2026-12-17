// Entry point: restore the settings and the explorer width, draw the window, then start
// listening to the core, which also loads everything the first time.
import { render } from "preact";
import { App } from "./app";
import { restoreExplorerWidth } from "./layout";
import { keepQueries } from "./savedQueries";
import { restoreSettings } from "./settings";
import "./styles.css";
import { start } from "./contact";

restoreSettings();
keepQueries();
restoreExplorerWidth();
render(<App />, document.getElementById("app")!);

// Nothing is dropped into this window. Without this the web view would open a
// dropped file or link in place of the page.
for (const type of ["dragover", "drop"]) window.addEventListener(type, (event) => event.preventDefault());

start();
