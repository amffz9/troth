// The window used against a real SQL Server: the one browser run in which
// nothing is made up. TestWindowAgainstRealServer (internal/endtoend) starts
// the server, the core and this script. The page stays open throughout, as a
// user's window would, while the Go test restarts and replaces the server.
//
// The two talk over this script's standard streams: it prints "ASK <what>",
// the Go test does it and answers "DONE". Anything else printed is for people.
import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { launchBrowser } from "./cdp.mjs";
import { cells, newQuery, resultTabs, run, waitForSuggestion, write } from "./queryscene.mjs";
import { command, footOf, header, openRow, pressButton, rowWords } from "./scene.mjs";

const { TROTH_URL: url, TROTH_PORT: port, TROTH_PASSWORD: password, TROTH_SHOTS: shots } = process.env;
const expected = JSON.parse(process.env.TROTH_EXPECTED); // what the server's own catalog says

const answers = createInterface({ input: process.stdin })[Symbol.asyncIterator]();

async function askGo(what) {
  console.log("ASK " + what);
  const { value } = await answers.next();
  assert.equal(value, "DONE", `the Go test could not ${what}`);
}

const page = await launchBrowser({ width: 1440, height: 900 });

async function screenshot(name) {
  if (!shots) return;
  mkdirSync(shots, { recursive: true });
  writeFileSync(join(shots, name + ".png"), await page.screenshot());
}

/** Expression: whether the connection's row has the dot, which only a connected one has. */
const hasDot = `!!document.querySelector('#tree .k-conn .dot')`;
const connected = () => page.waitFor(hasDot, 30000, "the connection connected in the explorer");
const tree = () => page.text("#tree");

/** Types into a field of the connection form, as a user tabbing to it would. */
async function fill(id, text) {
  await page.eval(`document.getElementById(${JSON.stringify(id)}).focus()`);
  await page.eval(`document.getElementById(${JSON.stringify(id)}).select()`);
  await page.type(text);
}

/** Accepts one database on its own page, which shows before and now. */
async function accept(database) {
  await command(page, "Open overview", `${database}, throwaway`);
  await page.waitFor(
    `document.querySelector('#accept-database:not(:disabled)')`,
    30000,
    database + " can be accepted",
  );
  await pressButton(page, "#accept-database");
  await page.waitFor(`!document.querySelector('.different')`, 30000, database + " accepted");
}

/** The column names and types on screen, as "Id int, Total money". */
const shownColumns = () =>
  page.eval(`(() => {
  const section = [...document.querySelectorAll('.structure .section')].find(s => s.querySelector('h2').textContent.startsWith('Columns'));
  const nameAndType = ([, name, type]) => name.textContent.trim() + ' ' + type.firstElementChild.textContent.trim();
  return [...section.querySelectorAll('[data-row]')].map(row => nameAndType([...row.cells])).join(', '); })()`);

async function firstConnection() {
  await command(page, "New connection…");
  // The form gives the focus to its first field; typing before that would be lost.
  await page.waitFor(`document.querySelector('.connform')?.contains(document.activeElement)`);
  await fill("conn-label", "throwaway");
  await fill("conn-port", port);
  await fill("conn-login", "sa");
  await fill("conn-password", password);
  await page.press("Enter");
  await connected();

  // Nothing else to press: the names are read after connecting.
  await screenshot("1-connected");
  await page.rowKey("Shop", "Enter", { exact: true });
  await page.waitFor(
    `document.getElementById('tree').textContent.includes('Orders')`,
    30000,
    "the names read",
  );
  await openRow(page, "Orders");
  assert.equal(await shownColumns(), expected.orders, "columns on screen against the server's catalog");
  assert.match(await page.text("#panel"), /Customers/, "the foreign key's target is shown");
  await screenshot("2-table");
}

/**
 * Writes and runs queries. The Go test asks the server itself what came of
 * them, on a connection of its own.
 */
async function queries() {
  await newQuery(page, "Shop");
  await page.type("SELECT * FROM dbo.Orders AS o JOIN ");
  await waitForSuggestion(page, "dbo.Customers AS c ON c.Id = o.CustomerId");
  await page.press("Escape");

  // Nobody has said what this connection is, so it counts as live, and sa could change it.
  await write(page, "SELECT DB_NAME() AS place");
  await page.press("Enter", ["Ctrl"]);
  await pressButton(page, ".query-bar .btn", "Allow for this session");
  await page.waitFor(`document.querySelector('.allow-question')`);
  await pressButton(page, ".allow-question .btn", "Allow until I disconnect");
  await page.waitFor(`!document.getElementById('query-run').disabled`);
  await run(page, "SELECT DB_NAME() AS place");
  assert.deepEqual(await cells(page, 1), ["Shop"]);
  await run(page, "INSERT INTO dbo.Customers VALUES (1)");
  assert.match(await page.text(".run-messages"), /Nothing was sent to the server/);
  await askGo("check that there are 0 customers");

  await command(page, "Environment: dev", "throwaway,");
  await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
  await pressButton(page, ".question .btn", "Make it dev");
  await page.waitFor(
    `!/live/.test(document.getElementById('query-run').textContent)`,
    30000,
    "a dev database",
  );
  await run(page, "INSERT INTO dbo.Customers VALUES (1), (2)");
  await page.waitFor(`document.querySelector('.query-transaction')?.textContent.includes('2 rows changed')`);
  await page.press("Enter", ["Ctrl", "Shift"]);
  await page.waitFor(`!document.querySelector('.query-transaction')`, 30000, "the commit");
  await askGo("check that there are 2 customers");

  await run(page, "DELETE FROM dbo.Customers");
  await page.press("Backspace", ["Ctrl", "Shift"]);
  await page.waitFor(`!document.querySelector('.query-transaction')`, 30000, "the rollback");
  await askGo("check that there are 2 customers");

  await run(page, "SELECT TOP (1200) ROW_NUMBER() OVER (ORDER BY (SELECT 1)) AS n FROM sys.all_columns");
  assert.match((await resultTabs(page))[0], /500\+ rows/);
  await run(page, "SELECT * FROM dbo.Nowhere");
  assert.match(await page.text(".run-messages"), /Invalid object name/);
  await screenshot("3-query");

  // This one is still open when the server is restarted.
  await run(page, "DELETE FROM dbo.Customers");
  await page.waitFor(`document.querySelector('.query-transaction')`);
}

/** The session died with the server, and with it what was not committed. The text must not. */
async function queryAfterRestart() {
  await askGo("check that there are 2 customers");
  await command(page, "Go to throwaway › Shop › Query 1");
  await page.waitFor(
    `/The transaction is gone/.test(document.querySelector('.query-page')?.textContent)`,
    30000,
    "the lost transaction explained",
  );
  assert.ok(!(await page.eval(`!!document.querySelector('.query-transaction')`)));
  await screenshot("5-query-after-restart");
  await run(page, "SELECT COUNT(*) AS n FROM dbo.Customers");
  assert.deepEqual(await cells(page, 1), ["2"]);
}

/** The window cannot know of a loss by itself. The first thing that asks the server finds out. */
async function noticeLoss() {
  if (await page.eval(hasDot)) await command(page, "Read the server list again", "throwaway,");
  await page.waitFor(`!${hasDot}`, 30000, "the lost connection shown");
}

async function afterRestart() {
  await askGo("restart the server");
  await noticeLoss();
  await command(page, "Go to throwaway › Shop › dbo.Orders");
  await page.waitFor(
    `/stale/.test(document.querySelector('.tab.on').textContent)`,
    30000,
    "the table read before the restart shown as stale",
  );

  await reviewCertificate();
  await screenshot("4-certificate");
  await pressButton(page, "#accept-certificate");
  await connected();
  // The server lists Shop as online before it lets anybody in. Nothing is pressed for that.
  await page.waitFor(
    `!/recovering|not ready|checking/.test(document.getElementById('tree').textContent)`,
    30000,
    "Shop open again",
  );
  await openRow(page, "Orders");
  await command(page, "Read again", "dbo.Orders,");
  await page.waitFor(`!!document.getElementById('read-at')`, 30000, "the table read again");
  assert.equal(await shownColumns(), expected.orders);
}

async function afterReplacement() {
  await askGo("replace the server");
  await noticeLoss();
  await reviewCertificate();
  await pressButton(page, "#accept-certificate");
  await connected();

  await page.waitFor(
    `/different database/.test(document.getElementById('tree').textContent)`,
    30000,
    "a different database in the explorer",
  );
  await screenshot("6-replaced");
  const everything = await page.text("body");
  assert.ok(!everything.includes(expected.onlyOnReplacement), "a table of the new server is on screen");
  await accept("Shop");
  // Right opens its row. F5 reads its names, whichever row of Shop is selected then.
  await page.rowKey("Shop", "ArrowRight", { exact: true });
  await page.press("F5");
  await page.waitFor(
    `document.getElementById('tree').textContent.includes(${JSON.stringify(expected.onlyOnReplacement)})`,
    30000,
    "the new server's own table",
  );
  await screenshot("7-accepted");
}

/** Connects until the server answers with its new certificate, then opens the review. */
async function reviewCertificate() {
  for (let attempt = 0; attempt < 100; attempt++) {
    if ((await rowWords(page, "throwaway")).includes("certificate changed")) break;
    // The foot of the explorer offers the one next step. There is none while it connects.
    if (/Try again|Connect/.test(await footOf(page, "throwaway"))) await pressButton(page, "#tree-foot .btn");
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  assert.match(await footOf(page, "throwaway"), /Review…/);
  await pressButton(page, "#tree-foot .btn", "Review…");
  await page.waitFor(`document.querySelector('.certificate')`);
}

try {
  await page.goto(url);
  await page.waitFor(`document.querySelector('.explorer')`);
  await firstConnection();
  await queries();
  await afterRestart();
  await queryAfterRestart();
  await afterReplacement();
  assert.deepEqual(page.consoleErrors, []);
  assert.deepEqual(page.cspViolations, []);
  console.log("the window agreed with the server at every step");
} catch (error) {
  await screenshot("failure").catch(() => {});
  console.error(error);
  console.error("explorer: " + (await tree().catch(() => "")));
  console.error("page: " + (await header(page).catch(() => "")));
  console.error("messages: " + (await page.text(".messages").catch(() => "")));
  process.exitCode = 1;
} finally {
  await page.close();
  process.stdin.destroy();
}
