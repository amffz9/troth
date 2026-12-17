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

/** The window cannot know of a loss by itself. The first thing that asks the server finds out. */
async function noticeLoss() {
  if (await page.eval(hasDot)) await command(page, "Read the server list again", "throwaway,");
  await page.waitFor(`!${hasDot}`, 30000, "the lost connection shown");
}

async function afterRestart() {
  await askGo("restart the server");
  await noticeLoss();
  assert.match(await header(page), /stale/i, "the table read before the restart is shown as stale");

  await reviewCertificate();
  await screenshot("3-certificate");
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
  await screenshot("4-replaced");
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
  await screenshot("5-accepted");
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
  await afterRestart();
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
