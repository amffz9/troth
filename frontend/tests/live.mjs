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
import { command, openRow, pressButton } from "./scene.mjs";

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

const connected = () =>
  page.waitFor(
    `/●\\s*CONNECTED/.test(document.getElementById('tree').textContent)`,
    30000,
    "CONNECTED in the explorer",
  );
const tree = () => page.text("#tree");

/** Types into the form field with this label, as a user tabbing to it would. */
async function fill(label, text) {
  const found = await page.eval(`(() => {
    const field = [...document.querySelectorAll('.connform label')].find(l => l.firstChild.textContent.trim() === ${JSON.stringify(label)})?.querySelector('input');
    field?.focus(); field?.select(); return !!field; })()`);
  assert.ok(found, "no field " + label);
  await page.type(text);
}

/** Ticks one database in the approval panel, marks it dev and approves it. */
async function approve(database) {
  const box = `document.querySelector('.approval input[aria-label=${JSON.stringify("Select " + database)}]')`;
  await page.waitFor(box, 30000, database + " offered for approval");
  await page.eval(`${box}.click()`);
  await page.eval(
    `(() => { const s = document.querySelector('.approval select[aria-label=${JSON.stringify("Environment for " + database)}]'); s.value = 'dev'; s.dispatchEvent(new Event('change', { bubbles: true })); })()`,
  );
  await pressButton(page, "#approve-selected");
  await page.waitFor(`!${box}`, 30000, database + " approved");
}

/** The column names and types on screen, as "Id int, Total money". */
const shownColumns = () =>
  page.eval(`(() => {
  const section = [...document.querySelectorAll('.objpanel section, .objpanel .section')].find(s => s.textContent.startsWith('COLUMNS'));
  return [...section.querySelectorAll('tbody tr')].map(tr => [...tr.cells].slice(1, 3).map(td => td.textContent.trim()).join(' ')).join(', '); })()`);

async function firstConnection() {
  await command(page, "New connection");
  await page.waitFor(`document.querySelector('.connform')`);
  await fill("Label", "throwaway");
  await fill("Port", port);
  await fill("Login", "sa");
  await fill("Password", password);
  await page.press("Enter");
  await connected();

  const before = await tree();
  assert.ok(
    before.includes("Shop") && !before.includes("Orders"),
    "before approval only the database may be listed: " + before,
  );
  await screenshot("1-approval");
  await approve("Shop");

  await page.rowKey("Shop", "Enter", { exact: true });
  await page.waitFor(
    `document.getElementById('tree').textContent.includes('Orders')`,
    30000,
    "the names read",
  );
  await openRow(page, "Orders");
  assert.equal(await shownColumns(), expected.orders, "columns on screen against the server's catalog");
  assert.match(await page.text(".objpanel"), /Customers/, "the foreign key's target is shown");
  await screenshot("2-table");
}

async function afterRestart() {
  await askGo("restart the server");
  // The window cannot know yet. The first thing that asks the server finds out.
  await command(page, "Read the server list again: throwaway");
  await page.waitFor(
    `!/●\\s*CONNECTED/.test(document.getElementById('tree').textContent)`,
    30000,
    "the lost connection shown",
  );
  await page.waitFor(
    `/STALE/.test(document.querySelector('.objpanel .ohead').textContent)`,
    1000,
    "the table read before the restart shown as STALE",
  );

  await reviewCertificate();
  await screenshot("3-certificate");
  await pressButton(page, "#accept-certificate");
  await connected();
  // A server that has just started may need a moment before it can be verified.
  for (
    let attempt = 0;
    attempt < 50 && /CANNOT VERIFY/.test(await page.findRow("Shop", { exact: true }));
    attempt++
  ) {
    await command(page, "Read the server list again: throwaway");
    await new Promise((resolve) => setTimeout(resolve, 300));
  }
  await command(page, "Load names: Shop on throwaway");
  await openRow(page, "Orders");
  await command(page, "Refresh dbo.Orders");
  await page.waitFor(
    `!/STALE/.test(document.querySelector('.objpanel .ohead').textContent)`,
    30000,
    "the table read again",
  );
  assert.equal(await shownColumns(), expected.orders);
}

async function afterReplacement() {
  await askGo("replace the server");
  await command(page, "Read the server list again: throwaway");
  await page.waitFor(
    `!/●\\s*CONNECTED/.test(document.getElementById('tree').textContent)`,
    30000,
    "the lost connection shown",
  );
  await reviewCertificate();
  await pressButton(page, "#accept-certificate");
  await connected();

  await page.waitFor(
    `/IDENTITY CHANGED/.test(document.getElementById('tree').textContent)`,
    30000,
    "IDENTITY CHANGED in the explorer",
  );
  await screenshot("4-replaced");
  const everything = await page.text("body");
  assert.ok(
    !everything.includes(expected.onlyOnReplacement),
    "a table of the unapproved server is on screen",
  );
  await approve("Shop");
  await command(page, "Load names: Shop on throwaway");
  await page.waitFor(
    `document.getElementById('tree').textContent.includes(${JSON.stringify(expected.onlyOnReplacement)})`,
    30000,
    "the approved server's own table",
  );
  await screenshot("5-approved-again");
}

/** Connects until the server answers with its new certificate, then opens the review. */
async function reviewCertificate() {
  const waiting = `/CERTIFICATE CHANGED/.test(document.getElementById('tree').textContent)`;
  for (let attempt = 0; attempt < 100 && !(await page.eval(waiting)); attempt++) {
    await command(page, "Retry connecting throwaway");
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  await page.waitFor(waiting, 1000, "CERTIFICATE CHANGED in the explorer");
  await command(page, "Review the changed certificate of throwaway");
  await page.waitFor(`document.querySelector('.certificate-panel')`);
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
  process.exitCode = 1;
} finally {
  await page.close();
  process.stdin.destroy();
}
