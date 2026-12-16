// Entry point: restore the saved explorer width, draw the window, then start
// listening to the core, which also loads everything the first time.
import { render } from "preact";
import { App } from "./app";
import { savedExplorerWidth } from "./splitter";
import { state } from "./store";
import "./styles.css";
import { start } from "./contact";

state.explorerWidth = savedExplorerWidth();
render(<App />, document.getElementById("app")!);

// Nothing is dropped into this window. Without this the web view would open a
// dropped file or link in place of the page.
for (const type of ["dragover", "drop"]) window.addEventListener(type, (event) => event.preventDefault());

start();
