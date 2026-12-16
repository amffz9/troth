// Takes screenshots of the demo in its main states, light and dark.
// Usage: node tests/screens.mjs <output folder>
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { launchBrowser, startDemo } from "./cdp.mjs";
import { command, expandBilling, openSearch, pressButton } from "./scene.mjs";
import { wireInto } from "./wire.mjs";

const rowAction = (b, text, key = "Enter") => b.rowKey(text, key);

/** The screens that say something is old, changed or unsafe. The wire makes them happen. */
async function warningScreens(shot) {
  await b.goto(demo.url);
  await b.waitFor(`document.querySelectorAll('.trow').length > 8`);
  const wire = await wireInto(b);
  await b.eval(`document.getElementById('dismiss-warnings')?.click()`);

  await b.rowKey("edge-mac", null);
  await shot("18-unverified-certificate-badge");

  await command(b, "Review the changed certificate of restarted-dev");
  await b.waitFor(`document.querySelector('.certificate-panel')`);
  await shot("19-changed-certificate");

  await expandBilling(b);
  await b.rowKey("vOpenOrders", "Enter", { exact: true });
  await b.waitFor(`document.querySelector('.objpanel .ohead')?.textContent.includes('◷')`);
  await pressButton(b, ".subtabs button", "Source");
  await b.waitFor(`document.querySelector('.source-head')?.textContent.includes('◷')`);
  await shot("20-source-of-a-view");

  await b.rowKey("no user objects listed", null);
  await shot("23-name-list-as-a-server-gives-it");

  await wire.offline(true);
  await pressButton(b, ".explorer-head button", "Refresh");
  await b.waitFor(`document.querySelector('.lost-contact')`);
  await shot("21-no-contact");
  await wire.offline(false);
  await b.waitFor(`!document.querySelector('.lost-contact')`);

  await command(b, "Review databases on billing-dev");
  await b.waitFor(`document.querySelector('.approval input[aria-label="Select Shop"]')`);
  await b.eval(`document.querySelector('.approval input[aria-label="Select Shop"]').click()`);
  await wire.change(
    "approval",
    `(reply) => { reply.value.rows.find(r => r.observed?.name === "Shop").evidenceToken = "newer"; return reply; }`,
  );
  await b.core("setEnvironment", { profile: "p-billing", database: "p-billing/billing", environment: "dev" });
  await b.waitFor(`document.querySelector('.changed-evidence')`);
  await shot("22-evidence-changed");
}

const out = process.argv[2] || "screens";
mkdirSync(out, { recursive: true });
const demo = await startDemo();
const b = await launchBrowser({ width: 1440, height: 860 });
if (!b) {
  console.error("no browser found");
  process.exit(1);
}
try {
  for (const dark of [false, true]) {
    await b.theme(dark);
    await b.goto(demo.url);
    await b.waitFor(`document.querySelectorAll('.trow').length > 3`);
    const shot = async (name) => {
      await new Promise((r) => setTimeout(r, 450));
      writeFileSync(join(out, `${name}-${dark ? "dark" : "light"}.png`), await b.screenshot());
    };
    await rowAction(b, "billing-dev");
    await rowAction(b, "Billing", "ArrowRight");
    await b.waitFor(`document.body.textContent.includes('Customers')`);
    await rowAction(b, "live-main");
    await rowAction(b, "Reporting", "ArrowRight");
    await rowAction(b, "old-dev", "ArrowRight");
    await b.waitFor(`document.body.textContent.includes('OldSales')`);
    await rowAction(b, "Orderstable");
    await b.waitFor(`document.querySelector('.objpanel .cols')`);
    await shot("01-tree-and-object");

    await b.eval(
      `[...document.querySelectorAll('.trow')].find(r => r.textContent.includes('Reporting')).scrollIntoView()`,
    );
    const idx = await b.eval(
      `[...document.querySelectorAll('.trow')].filter(r => r.textContent.startsWith('Orders')).length`,
    );
    await b.eval(
      `[...document.querySelectorAll('.trow')].filter(r => r.textContent.startsWith('Orders'))[${idx - 1}].click()`,
    );
    await b.eval(`document.getElementById('tree').focus()`);
    await b.press("Enter");
    await b.waitFor(`document.body.textContent.includes('HIDDEN (no permission)')`);
    await b.press("i", ["Ctrl"]);
    await b.waitFor(`document.querySelector('.details .field')`);
    await shot("02-partial-object-with-details");
    await b.press("i", ["Ctrl"]);

    await b.press("k", ["Ctrl"]);
    await b.waitFor(`document.activeElement && document.activeElement.id === 'palette-input'`);
    await b.type("orders");
    await b.waitFor(`document.querySelectorAll('.palette .hits li').length > 2`);
    await shot("03-search");
    await b.press("Escape");

    await b.press("p", ["Ctrl", "Shift"]);
    await b.waitFor(`document.activeElement && document.activeElement.id === 'palette-input'`);
    await b.type("review databases on billing");
    await b.press("Enter");
    await b.waitFor(`document.querySelector('.approval tr.arow')`);
    await shot("04-approval");

    await openSearch(b, "gpj");
    const n = await b.eval(
      `[...document.querySelectorAll('.palette .hits li')].findIndex(x => x.textContent.includes('javascript'))`,
    );
    for (let i = 0; i < n; i++) await b.press("ArrowDown");
    await b.press("Enter");
    await b.waitFor(
      `document.querySelector('.objpanel .ohead')?.textContent.includes('javascript') && document.querySelector('.objpanel .cols')`,
    );
    await shot("05-hostile-object");
    await b.eval(
      `[...document.querySelectorAll('.subtabs button')].find(x => x.textContent.includes('Source')).click()`,
    );
    await b.waitFor(`document.querySelector('pre.code')`);
    await shot("06-hostile-ddl");

    await b.press("p", ["Ctrl", "Shift"]);
    await b.waitFor(`document.activeElement && document.activeElement.id === 'palette-input'`);
    await b.type("verify billing on");
    await b.press("Enter");
    await b.waitFor(`document.querySelector('.verify table')`, 10000);
    await shot("07-verify");

    await b.press("p", ["Ctrl", "Shift"]);
    await b.waitFor(`document.activeElement && document.activeElement.id === 'palette-input'`);
    await b.type("connect staging");
    await shot("08-command-palette");
    await b.press("Enter");
    await b.waitFor(`document.querySelector('.connform')`);
    await shot("09-connection-form");

    await rowAction(b, "Warehouse", "ArrowRight");
    await b.waitFor(`document.body.textContent.includes('T0000')`, 10000);
    await b.press("End");
    await shot("10-warehouse-5000");

    await b.rowKey("OldSales", null, { exact: true });
    await b.press("ArrowDown");
    await b.press("ArrowUp");
    await b.waitFor(`document.getElementById('row-status')`);
    await shot("11-row-status");

    await b.eval(`document.getElementById('splitter').focus()`);
    for (let i = 0; i < 3; i++) await b.press("ArrowRight", ["Shift"]);
    await shot("12-explorer-wider");
    await b.press("ArrowLeft", ["Shift"]);
    await b.press("ArrowLeft", ["Shift"]);
    await b.press("ArrowLeft", ["Shift"]);

    const openRow = async (name) => {
      await b.rowKey(name, "Enter", { exact: true });
      await b.waitFor(
        `document.querySelector('.objpanel .ohead')?.textContent.includes(${JSON.stringify(name)}) && document.querySelector('.objpanel .structure')`,
      );
    };
    await openRow("Seq_OrderNumber");
    await shot("13-sequence-properties");

    await openRow("Prices");
    await shot("14-not-shown-block");

    await b.press("i", ["Ctrl"]);
    await b.waitFor(`document.querySelector('.details')`);
    // With details open beside the default explorer, the object view is about 560 px wide.
    await shot("15-narrow-object-header");
    await b.press("i", ["Ctrl"]);

    await b.press("n", ["Ctrl"]);
    await b.waitFor(`document.querySelector('.connform .field-hint')`);
    await b.eval(
      `document.querySelector('.connform select[aria-describedby=hint-tls]').value = 'pin-first-use'`,
    );
    await shot("16-new-connection-form");

    await b.eval(`document.getElementById('dismiss-warnings')?.click()`);
    await b.waitFor(`!document.querySelector('.warnings li')`);
    await shot("17-warnings-dismissed");
    await warningScreens(shot);
  }
  if (b.consoleErrors.length) console.error("console errors:", b.consoleErrors);
  if (b.cspViolations.length) console.error("CSP violations:", b.cspViolations);
  console.log("screenshots in", out);
} finally {
  await b.close();
  demo.stop();
}
