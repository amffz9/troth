// An engine without schemas or other databases, as the demo's SQLite file
// notes.db of the connection "notebook" has it: the explorer, the page of a
// table and its details show no schema level and no schema word, and nothing
// offers names of other databases.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { openRow, session, skip } from "./scene.mjs";

describe("A connection of an engine without schemas", { skip }, () => {
  let started;
  before(async () => {
    started = await session();
    const { page } = started;
    await page.rowKey("notebook", "Enter", { exact: true });
    await page.rowKey("notes.db", "Enter", { exact: true });
    await page.waitFor(
      `[...document.querySelectorAll('.trow .name')].some(name => name.textContent === 'tags')`,
    );
  });
  after(async () => {
    await started?.stop();
  });

  it("lists its tables under their kind, with no schema between", async () => {
    const { page } = started;
    const rows = await page.eval(
      `[...document.querySelectorAll('.trow')].map(row => row.textContent.trim())`,
    );
    const below = rows.slice(rows.findIndex((text) => text.startsWith("notes.db")) + 1);
    assert.ok(
      below.some((text) => text.startsWith("notes")),
      "notes: " + below.join(" | "),
    );
    assert.ok(!below.some((text) => text === "" || /^schema\b/i.test(text)), below.join(" | "));
    assert.ok(!(await page.text("#tree")).includes(".notes"), "a name begins with a dot");
  });

  it("opens a table whose page and details never speak of a schema", async () => {
    const { page } = started;
    await openRow(page, "notes");
    const shown = await page.text("#panel");
    assert.ok(shown.includes("tag_id"), shown);
    assert.ok(!/schema/i.test(shown), "the page speaks of a schema: " + shown);
    assert.ok(!shown.includes(".notes") && !shown.includes(".tags"), "a name begins with a dot: " + shown);
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`!!document.querySelector('.details')`);
    const details = await page.text(".details");
    assert.ok(!/schema/i.test(details), "the details speak of a schema: " + details);
  });

  it("offers no names of other databases for a query there", async () => {
    const { page } = started;
    await page.rowKey("notes.db", null, { exact: true });
    await page.press("q", ["Ctrl"]);
    await page.waitFor(`!!document.getElementById('sql-editor')`, 6000, "a query of notes.db");
    await page.press("p", ["Ctrl", "Shift"]);
    await page.waitFor(`document.activeElement?.id === 'palette-input'`, 3000, "action input focused");
    await page.type("Write names as");
    const entry = await page.waitFor(
      `[...document.querySelectorAll('#palette-list [role=option]')].map(li => li.title + ' ' + li.textContent).find(text => text.includes('Write names as'))`,
      3000,
      "the entry",
    );
    assert.match(entry, /Database\.Table/);
    assert.match(entry, /cannot name another database/);
    await page.press("Escape");
  });
});
