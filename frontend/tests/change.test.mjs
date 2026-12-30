// Changing structure: a form, then the plan with its warnings, its database
// and its exact SQL, then an operation-specific confirmation. The demo changes its own
// structure, so the page of the table shows the result.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  command,
  expandBilling,
  isOpen,
  openRow,
  pressButton,
  requestToClose,
  session,
  skip,
} from "./scene.mjs";
import { textIn } from "./queryscene.mjs";

/** A fresh window before all tests of a group, closed after them. The clipboard is the test's own. */
function eachFresh(use) {
  let started;
  before(async () => {
    started = await session();
    await started.page.eval(
      `navigator.clipboard.writeText = async (text) => void (window.__copied = text); undefined`,
    );
    use(started);
  });
  after(async () => {
    const { consoleErrors, cspViolations } = started?.page ?? {};
    await started?.stop();
    assert.deepEqual([consoleErrors, cspViolations], [[], []]);
  });
}

const fieldValue = (id, value) =>
  `(() => { const field = document.getElementById(${JSON.stringify(id)}); field.focus(); field.select(); return true; })()`;

/** Types into a field of the form, as a user would. */
async function fill(page, id, text) {
  await page.waitFor(`!!document.getElementById(${JSON.stringify(id)})`, 5000, `the field ${id}`);
  await page.eval(fieldValue(id, text));
  await page.type(text);
}

/** Goes to an open tab by its exact name, through the list of actions. */
async function goToTab(page, name) {
  await page.press("p", ["Ctrl", "Shift"]);
  await page.waitFor(`document.activeElement?.id === 'palette-input'`, 3000, "action input focused");
  await page.type(`Go to ${name}`);
  const position = await page.waitFor(
    `1 + [...document.querySelectorAll('#palette-list [role=option]')].findIndex((li) => li.title.startsWith('Go to') && li.title.includes(${JSON.stringify(name)}))`,
    3000,
    `the tab ${name}`,
  );
  for (let i = 1; i < position; i++) await page.press("ArrowDown");
  await page.press("Enter");
  await page.waitFor(
    `document.querySelector('.tab.on .tab-name')?.textContent === ${JSON.stringify(name)}`,
    5000,
    `on the tab ${name}`,
  );
}

const isReviewed = `!!document.querySelector('.change-review')`;
const script = (page) => page.text(".change-script");

/** Opens a structure button of the open table. */
const tableButton = (page, label) => pressButton(page, ".change-actions .btn", label);
const confirmChange = (page, label) => pressButton(page, ".dock .change-confirm", label);
const focusedMenuLabel = `document.activeElement.querySelector('.menu-label')?.firstElementChild.textContent`;

describe("Adding a column", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  before(async () => {
    await page.send("Emulation.setDeviceMetricsOverride", {
      width: 1280,
      height: 720,
      deviceScaleFactor: 1,
      mobile: false,
    });
    await expandBilling(page);
    await openRow(page, "Customers");
    await page.waitFor(isOpen("dbo.Customers"), 5000, "Customers");
  });

  it("keeps the structure toolbar on one row and returns focus after closing a menu", async () => {
    assert.deepEqual(
      await page.eval(
        `[...document.querySelectorAll('.change-actions .btn')].map(b => b.textContent.trim())`,
      ),
      ["Add column…", "Add", "Table actions"],
    );
    assert.equal(
      await page.eval(
        `new Set([...document.querySelectorAll('.change-actions .btn')].map(b => b.offsetTop)).size`,
      ),
      1,
    );
    await tableButton(page, "Table actions");
    await page.waitFor(`!!document.querySelector('.menu')`, 2000, "the table actions menu");
    assert.equal(await page.eval(focusedMenuLabel), "Rename table…");
    assert.equal(await page.eval(`document.querySelectorAll('.menu > [role=group]').length`), 2);
    await page.press("ArrowDown");
    assert.equal(await page.eval(focusedMenuLabel), "Delete table…");
    await page.press("Escape");
    await page.waitFor(
      `document.activeElement.matches('.change-actions button[aria-expanded=false]') &&
        document.activeElement.textContent.trim() === 'Table actions'`,
      2000,
      "focus returned to Table actions",
    );
  });

  it("opens a form whose type field suggests the engine's types", async () => {
    await tableButton(page, "Add column…");
    await page.waitFor(`!!document.getElementById('chg-name')`, 5000, "the form");
    assert.ok(await page.eval(`document.querySelectorAll('#chg-types option').length > 5`));
    assert.equal(await page.eval(`document.getElementById('chg-type').getAttribute('list')`), "chg-types");
    assert.match(await page.text(".change-where"), /Billing.*billing-dev.*SQL Server/);
  });

  it("says at the field why a value cannot be used", async () => {
    await fill(page, "chg-name", "Email");
    await fill(page, "chg-type", "varchar(30)");
    await pressButton(page, ".dock button", "Review the change");
    await page.waitFor(`!!document.querySelector('#hint-chg-name.refusal')`, 5000, "a refusal at the name");
    assert.match(await page.text("#hint-chg-name"), /has a column Email already/);
    assert.equal(await page.eval(isReviewed), false);
  });

  it("shows the plan: the database, the warnings and the exact SQL", async () => {
    await fill(page, "chg-name", "Phone");
    await pressButton(page, ".dock button", "Review the change");
    await page.waitFor(isReviewed, 5000, "the plan");
    assert.match(await page.text(".change-summary"), /Add column Phone to dbo\.Customers/);
    assert.match(await page.text(".change-summary"), /Target\s*Billing on billing-dev/);
    assert.match(await page.text(".change-summary"), /Locks\s*An exclusive lock on the target table/);
    assert.match(await page.text(".change-summary"), /Commit\s*The transaction commits automatically/);
    const sql = await script(page);
    assert.match(sql, /ALTER TABLE \[dbo\]\.\[Customers\] ADD \[Phone\] varchar\(30\) NULL;/);
    assert.match(sql, /SET XACT_ABORT ON;/);
    assert.match(sql, /COMMIT TRANSACTION;/);
    assert.ok(await page.eval(`!document.querySelector('.dock .change-confirm').disabled`));
    assert.equal(await page.text(".dock .change-confirm"), "Add a column");
    assert.match(await page.text(".change-reverse summary"), /reverses it/);
    assert.doesNotMatch(await page.text(".change-reverse"), /undo the/i);
  });

  it("copies the script, and opens it in a query tab", async () => {
    await pressButton(page, ".dock .btn", "Copy script");
    await page.waitFor(`window.__copied?.includes('ADD [Phone]')`, 3000, "the copied script");
    await pressButton(page, ".dock .btn", "Open in a query tab");
    await page.waitFor(
      `document.querySelector('.tab.on')?.textContent.includes('Query')`,
      5000,
      "a query tab",
    );
    await page.waitFor(`!!document.getElementById('sql-editor')`, 5000, "the text of the query");
    assert.match(await textIn(page), /ADD \[Phone\]/);
    await goToTab(page, "Add a column: dbo.Customers");
    await page.waitFor(isReviewed, 5000, "the plan again");
  });

  it("runs once, and the table shows the new column", async () => {
    await confirmChange(page, "Add a column");
    await page.waitFor(`!!document.querySelector('.change-outcome')`, 5000, "the outcome");
    assert.match(await page.text(".change-outcome"), /Committed/);
    assert.equal(
      await page.eval(`!!document.querySelector('.dock .change-confirm')`),
      false,
      "the confirmation is removed after the change",
    );
    await goToTab(page, "dbo.Customers");
    await page.waitFor(
      `[...document.querySelectorAll('.structure [data-row]')].some(row => row.textContent.includes('Phone'))`,
      8000,
      "the column Phone on the page of the table",
    );
  });
});

describe("Deleting and foreign keys", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  before(async () => {
    await expandBilling(page);
    await openRow(page, "Customers");
  });

  it("a column is deleted from its menu, with what is lost said first", async () => {
    await page.eval(
      `[...document.querySelectorAll('.structure [data-row]')].find(row => row.textContent.includes('RegionId')).focus()`,
    );
    await page.press("F10", ["Shift"]);
    await page.waitFor(`!!document.querySelector('.menu')`, 2000, "the menu of the column");
    for (let i = 0; i < 30 && (await page.eval(focusedMenuLabel)) !== "Delete…"; i++) {
      await page.press("ArrowDown");
    }
    await page.press("Enter");
    await page.waitFor(isReviewed, 5000, "the plan, written at once");
    assert.match(await script(page), /ALTER TABLE \[dbo\]\.\[Customers\] DROP COLUMN \[RegionId\];/);
    assert.match(await page.text(".change-warnings"), /deleted with the column/);
    assert.equal(await page.text(".dock .change-confirm.danger"), "Delete a column");
    const warningsFirst = await page.eval(
      `document.querySelector('.change-warnings').compareDocumentPosition(document.querySelector('.change-script')) & Node.DOCUMENT_POSITION_FOLLOWING`,
    );
    assert.ok(warningsFirst, "the warnings stand before the script");
  });

  it("the form of a foreign key completes tables and columns from what is held", async () => {
    await goToTab(page, "dbo.Customers");
    await page.waitFor(`!!document.querySelector('.change-actions')`, 5000, "the page of Customers");
    await page.eval(`document.querySelector('.change-actions .btn[aria-haspopup=menu]').focus()`);
    await page.press("ArrowDown");
    await page.waitFor(`!!document.querySelector('.menu')`, 2000, "the Add menu");
    assert.equal(await page.eval(focusedMenuLabel), "Add index…");
    await page.press("ArrowDown");
    assert.equal(await page.eval(focusedMenuLabel), "Add foreign key…");
    await page.press("Enter");
    await page.waitFor(`!!document.getElementById('chg-refTable')`, 5000, "the form");
    const tables = await page.eval(`[...document.querySelectorAll('#chg-tables option')].map(o => o.value)`);
    assert.ok(tables.includes("Orders"), `tables offered: ${tables}`);
    await page.eval(
      `[...document.querySelectorAll('#chg-columns .choice')].find(c => c.textContent.includes('RegionId')).querySelector('input').click()`,
    );
    await fill(page, "chg-refTable", "Customers");
    await page.waitFor(
      `document.getElementById('chg-refColumns-0')?.value === 'Id'`,
      3000,
      "its primary key filled in",
    );
    assert.ok(
      await page.eval(
        `[...document.querySelectorAll('#chg-ref-columns option')].some(o => o.value === 'Email')`,
      ),
    );
    await pressButton(page, ".dock button", "Review the change");
    await page.waitFor(isReviewed, 5000, "the plan");
    assert.match(
      await script(page),
      /FOREIGN KEY \(\[RegionId\]\)\s+REFERENCES \[dbo\]\.\[Customers\] \(\[Id\]\)/,
    );
  });
});

describe("A lost structure change reply", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));
  it("keeps the spent plan disabled and describes the uncertain outcome", async () => {
    await expandBilling(page);
    await command(page, "New table…", "Billing");
    await page.waitFor("document.getElementById('chg-columns-0-name')");
    await fill(page, "chg-name", "UnconfirmedTable");
    await fill(page, "chg-columns-0-name", "Id");
    await fill(page, "chg-columns-0-type", "int");
    await pressButton(page, ".dock button", "Review the change");
    await page.waitFor(isReviewed);
    await wire.change("runPlan", () => ({ noAnswer: true, error: "No reply" }));
    await confirmChange(page, "Create a table");
    await page.waitFor("document.querySelector('.change-outcome')");
    assert.match(await page.text(".change-outcome"), /Outcome unknown.*refresh the schema/);
    assert.match(await page.text(".dock"), /Plan again/);
    assert.equal(await page.eval("!!document.querySelector('.change-confirm')"), false);
    assert.equal((await wire.calls("runPlan")).length, 1);
  });
});

describe("Closing the window while a change is being made", { skip }, () => {
  let page, wire;
  eachFresh((started) => ({ page, wire } = started));
  it("asks first", async () => {
    await expandBilling(page);
    await command(page, "New table…", "Billing");
    await page.waitFor("document.getElementById('chg-columns-0-name')");
    await fill(page, "chg-name", "SlowTable");
    await fill(page, "chg-columns-0-name", "Id");
    await fill(page, "chg-columns-0-type", "int");
    await pressButton(page, ".dock button", "Review the change");
    await page.waitFor(isReviewed);
    await wire.hold("runPlan");
    await confirmChange(page, "Create a table");
    await wire.waitForHeld();
    await requestToClose(page);
    await page.waitFor(`document.querySelector('.question')?.textContent.includes('a change is being made')`);
    assert.deepEqual(await wire.calls("closeWindow"), []);
    await pressButton(page, ".question .btn", "Stop and close");
    await page.waitFor(`window.__wire.calls.some(call => call.method === 'closeWindow')`);
  });
});

describe("A new table", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("is made from the list of actions, and shows in the explorer", async () => {
    await expandBilling(page);
    await command(page, "New table…", "Billing");
    await page.waitFor(`!!document.getElementById('chg-columns-0-name')`, 5000, "the form");
    assert.equal(await page.eval(`document.getElementById('chg-schema').value`), "dbo");
    await fill(page, "chg-name", "Notes");
    await fill(page, "chg-columns-0-name", "Id");
    await fill(page, "chg-columns-0-type", "int");
    await page.eval(`document.getElementById('chg-columns-0-nullable').click()`);
    await page.eval(`document.getElementById('chg-columns-0-identity').click()`);
    await pressButton(page, ".change-form .btn", "Add a column");
    await fill(page, "chg-columns-1-name", "Body");
    await fill(page, "chg-columns-1-type", "nvarchar(400)");
    await page.eval(
      `[...document.querySelectorAll('#chg-primaryKey .choice')].find(c => c.textContent.includes('Id')).querySelector('input').click()`,
    );
    await fill(page, "chg-columns-0-name", "Renamed");
    assert.equal(await page.eval("document.querySelector('#chg-primaryKey input').checked"), true);
    await fill(page, "chg-columns-0-name", "Id");
    await pressButton(page, ".dock button", "Review the change");
    await page.waitFor(isReviewed, 5000, "the plan");
    const sql = await script(page);
    assert.match(sql, /CREATE TABLE \[dbo\]\.\[Notes\]/);
    assert.match(sql, /\[Id\] int IDENTITY\(1, 1\) NOT NULL/);
    assert.match(sql, /PRIMARY KEY \(\[Id\]\)/);
    await confirmChange(page, "Create a table");
    await page.waitFor(`!!document.querySelector('.change-outcome')`, 5000, "the outcome");
    assert.match(await page.text(".change-outcome"), /Committed/);
    await page.waitFor(
      `document.getElementById('tree').textContent.includes('Notes')`,
      8000,
      "Notes in the explorer",
    );
  });
});

describe("A read-only database", { skip }, () => {
  let page;
  eachFresh((started) => ({ page } = started));

  it("shows the actions disabled, with the reason", async () => {
    await page.rowKey("live-main", "Enter");
    await page.rowKey("Scratch", "Enter", { exact: true });
    await page.waitFor(
      `document.getElementById('tree').textContent.includes('ImportBatch')`,
      8000,
      "ImportBatch",
    );
    await openRow(page, "ImportBatch");
    await page.waitFor(`!!document.querySelector('.change-actions')`, 5000, "the structure buttons");
    assert.ok(
      await page.eval(`[...document.querySelectorAll('.change-actions .btn')].every(b => b.disabled)`),
    );
    assert.match(await page.text(".change-actions .field-hint"), /read-only in Troth/);
  });
});
