// Takes screenshots of the demo in its main states, light and dark.
// Usage: node tests/screens.mjs <output folder> [width]
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { launchBrowser, startDemo } from "./cdp.mjs";
import {
  closePalette,
  command,
  expandBilling,
  footOf,
  isOpen,
  openRow,
  openSearch,
  pressButton,
} from "./scene.mjs";
import { wireInto } from "./wire.mjs";

const out = process.argv[2] || "screens";
const width = Number(process.argv[3]) || 1440;
mkdirSync(out, { recursive: true });
const demo = await startDemo();
const page = await launchBrowser({ width, height: 900 });

/** Opens the first hit that has this text. */
async function openHit(query, text) {
  await openSearch(page, query);
  const at = await page.eval(
    `[...document.querySelectorAll('#palette-list li')].findIndex(hit => hit.textContent.includes(${JSON.stringify(text)}))`,
  );
  for (let i = 0; i < at; i++) await page.press("ArrowDown");
  await page.press("Enter");
}

/** A table, its three views, and what lies over the window for a moment. */
async function objectScreens(shot) {
  await shot("01-start");
  await expandBilling(page);
  await openRow(page, "Orders");
  await shot("02-structure");
  await command(page, "Show Generated DDL");
  await page.waitFor(`document.querySelector('pre.code')`);
  await shot("03-generated-ddl");
  await command(page, "Show Neighbours");
  await page.waitFor(`document.querySelector('.neighbours')`);
  await shot("04-neighbours");
  await page.press("i", ["Ctrl"]);
  await page.waitFor(`document.querySelector('.details .field')`);
  await shot("05-how-this-is-known");
  await page.press("i", ["Ctrl"]);

  await openSearch(page, "orders");
  await shot("06-search");
  await closePalette(page);
  await page.press("F1");
  await page.waitFor(`document.activeElement?.id === 'palette-input'`);
  await shot("07-actions");
  await closePalette(page);
  await page.waitFor(`document.activeElement !== document.body`, 3000, "the focus back");
  await page.press("F10", ["Shift"]);
  await page.waitFor(`document.querySelector('.menu')`);
  await shot("08-menu");
  await page.press("Escape");

  await openHit("Orders", "live-main");
  await page.waitFor(
    `document.querySelector('.place.here .access-read') && document.querySelector('.structure')`,
  );
  await shot("09-live-and-partial");
  await openRow(page, "Invoices");
  await shot("10-stale");
  await openRow(page, "Prices");
  await shot("11-not-all-is-shown");
  await page.rowKey("Sequences", "ArrowRight", { exact: true });
  await openRow(page, "Seq_OrderNumber");
  await shot("12-sequence");
  await openHit("gpj", "javascript");
  await page.waitFor(`${isOpen("javascript")} && document.querySelector('.structure')`);
  await shot("13-hostile-names");
}

/** The pages of databases, connections and the window itself. */
async function otherPages(shot) {
  await command(page, "Open overview", "Billing, billing-dev");
  await page.waitFor(`document.querySelector('.overview')`);
  await shot("14-overview");
  await command(page, "Open overview", "Ledger, billing-dev");
  await page.waitFor(`document.querySelector('.different')`);
  await shot("15-different-database");
  await command(page, "What to look at");
  await page.waitFor(`document.querySelector('.attention')`);
  await shot("16-what-to-look-at");
  await command(page, "Review…", "restarted-dev,");
  await page.waitFor(`document.querySelector('.certificate')`);
  await shot("17-changed-certificate");
  await command(page, "Verify", "Billing, billing-dev");
  await page.waitFor(`document.querySelector('.verify .checks')`, 10000, "the result of Verify");
  await shot("18-verify");
  await command(page, "Connect…", "staging-copy,");
  await page.waitFor(`document.querySelector('.connform')`);
  await shot("19-connection");
  await command(page, "New connection…");
  await shot("20-new-connection");
  await command(page, "Settings");
  await page.waitFor(`document.querySelector('.segments')`);
  await shot("21-settings");
}

/** Marked rows, a long list, and a program that does not answer. */
async function explorerScreens(shot) {
  await footOf(page, "Archive");
  await shot("22-why-a-database-is-marked");
  await page.rowKey("Warehouse", "Enter", { exact: true });
  await page.waitFor(`document.getElementById('tree').textContent.includes('T0000')`, 10000, "5000 names");
  await page.press("End");
  await shot("23-a-long-list");

  const wire = await wireInto(page);
  await openRow(page, "Orders");
  await wire.offline(true);
  await page.core("disconnect", { profile: "p-restarted" }); // any event ends the waiting poll
  await page.waitFor(`document.querySelector('.lost-contact')`, 30000, "no contact");
  await shot("24-no-contact");
  await wire.offline(false);
  await page.waitFor(`!document.querySelector('.lost-contact')`, 30000, "contact again");
  while (await page.eval(`!!document.querySelector('.tabs .tab')`)) await page.press("w", ["Ctrl"]);
  await shot("25-tabs-closed");
}

/** A change of structure: its form, its plan with warnings, and the outcome. */
async function changeScreens(shot, column) {
  await expandBilling(page);
  await openRow(page, "Customers");
  await page.waitFor(`!!document.querySelector('.change-actions')`, 5000, "the structure buttons");
  await pressButton(page, ".change-actions .btn", "Add column…");
  await page.waitFor(`!!document.getElementById('chg-name')`, 5000, "the form");
  await page.eval(`document.getElementById('chg-name').focus()`);
  await page.type("Email");
  await page.eval(`document.getElementById('chg-type').focus()`);
  await page.type("varchar(30)");
  await pressButton(page, ".dock button", "Review the change");
  await page.waitFor(`!!document.querySelector('.refusal')`, 5000, "a refusal");
  await shot("26-change-form");
  await page.eval(`(() => { const f = document.getElementById('chg-name'); f.focus(); f.select(); })()`);
  await page.type(column);
  await page.eval(`document.getElementById('chg-nullable').click()`);
  await page.eval(`document.getElementById('chg-default').focus()`);
  await page.type("'none'");
  await pressButton(page, ".dock button", "Review the change");
  await page.waitFor(`!!document.querySelector('.change-review')`, 5000, "the plan");
  await shot("27-change-plan");
  await pressButton(page, ".dock .change-confirm", "Add a column");
  await page.waitFor(`!!document.querySelector('.change-outcome')`, 5000, "the outcome");
  await shot("28-change-committed");
  while (await page.eval(`!!document.querySelector('.tabs .tab')`)) await page.press("w", ["Ctrl"]);
}

try {
  for (const dark of [false, true]) {
    await page.theme(dark);
    await page.goto(demo.url);
    await page.waitFor(`document.querySelectorAll('.trow').length > 8`);
    const shot = async (name) => {
      await new Promise((resolve) => setTimeout(resolve, 450));
      writeFileSync(join(out, `${name}-${dark ? "dark" : "light"}.png`), await page.screenshot());
    };
    await objectScreens(shot);
    await changeScreens(shot, dark ? "Mobile" : "Phone"); // one demo for both: the first column stays
    await otherPages(shot);
    await explorerScreens(shot);
  }
  if (page.consoleErrors.length) console.error("console errors:", page.consoleErrors);
  if (page.cspViolations.length) console.error("CSP violations:", page.cspViolations);
  console.log("screenshots in", out);
} finally {
  await page.close();
  demo.stop();
}
