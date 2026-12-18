// What the window must show in full, without ambiguity, and for everybody:
// names in lists, engine words, contract fields, the TLS badge, the connection
// form, labels for assistive technology, and the explorer's width.
import assert from "node:assert/strict";
import { after, before, describe, it } from "node:test";
import { offeredColours, freeSwatch } from "../src/connectionSwatch.ts";
import { rowDomId } from "../src/domids.ts";
import { joinNames, qualifiedName, quoteName } from "../src/text.ts";
import {
  command,
  expandBilling,
  isOpen,
  openRow,
  openSearch,
  panel,
  pressButton,
  footOf,
  reloadList,
  rowWords,
  session,
  skip,
} from "./scene.mjs";

describe("Names and ids (no browser)", () => {
  it("names are put in brackets only where they would be ambiguous", () => {
    assert.equal(quoteName("Orders"), "Orders");
    assert.equal(quoteName("Größe_2"), "Größe_2");
    assert.equal(quoteName("odd]name"), "[odd]]name]");
    assert.equal(qualifiedName("a.b", "c"), "[a.b].c");
    assert.notEqual(qualifiedName("a.b", "c"), qualifiedName("a", "b.c"));
    assert.equal(joinNames(["first, second", "third"]), "[first, second], third");
    assert.equal(joinNames(["", "Id"]), "?, Id");
  });

  it("the suggested colour and glyph are never a pair another connection has", () => {
    const conns = [];
    for (let i = 0; i < 40; i++) {
      const swatch = freeSwatch("orders", conns);
      assert.match(swatch.glyph, /^O[1-9]?$/);
      assert.ok(
        !conns.some((c) => c.profile.colour === swatch.colour && c.profile.glyph === swatch.glyph),
        `${i}: ${JSON.stringify(swatch)} is taken`,
      );
      conns.push({ profile: swatch });
    }
    assert.equal(
      new Set(conns.slice(0, offeredColours().length).map((c) => c.profile.colour)).size,
      offeredColours().length,
      "a free colour was not used first",
    );
  });

  it("rows whose ids once collided have different element ids", () => {
    // These two have the same 31-multiplier hash and length, which the ids were made from.
    const [one, other] = ['["o","p","Aa"]', '["o","p","BB"]'];
    assert.notEqual(rowDomId(one), rowDomId(other));
    assert.equal(rowDomId(one), rowDomId(one));
  });
});

describe("Structure shows every part of the contract it has", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
    await expandBilling(page);
  });
  after(async () => {
    await started?.stop();
  });

  it("an incoming foreign key shows its columns on both sides, rules, state and reason", async () => {
    await openRow(page, "Orders");
    const section = await page.eval(
      `[...document.querySelectorAll('.section')].find(s => s.textContent.startsWith('Referenced by')).textContent`,
    );
    for (const want of [
      "sales.Refunds (OrderId) to Id",
      "FK_Refunds_Orders",
      "on delete cascade",
      "disabled",
      "not trusted",
      "Seen in the catalog of this read only.",
    ]) {
      assert.ok(section.includes(want), `missing ${want}: ${section}`);
    }
  });

  it("a unique constraint is called one in the index list", async () => {
    const row = await page.eval(
      `[...document.querySelectorAll('.section tr')].find(r => r.cells[1]?.textContent === 'UQ_Orders_Number')?.textContent`,
    );
    assert.ok(row?.includes("unique constraint"), row);
  });

  it("a catalog that changes during a read is said so, for names and for source", async () => {
    await wire.change(
      "connections",
      `(reply) => { reply.value[0].databases.find(d => d.name === "Billing").names = { state: "loading", attempt: 2, mark: {} }; return reply; }`,
    );
    await wire.change(
      "object",
      `(reply) => { if (reply.value.source) Object.assign(reply.value.source.unit, { state: "loading", attempt: 3 }); return reply; }`,
    );
    await footOf(page, "Billing");
    await reloadList(page);
    await page.waitFor(
      `document.getElementById('tree-foot')?.textContent.includes('catalog changing, retry 1')`,
      3000,
      "names retry",
    );
    // An event about the database makes the window fetch the open object again.
    await page.core("loadNames", { profile: "p-billing", database: "p-billing/billing" });
    await pressButton(page, ".views button", "Generated DDL");
    await page.waitFor(
      `document.getElementById('panel').textContent.includes('catalog changing, retry 2')`,
      5000,
      "source retry",
    );
    await wire.unchange("connections");
    await wire.unchange("object");
  });

  it("the reasons of a read mark are text, not only a tooltip", async () => {
    await wire.change(
      "object",
      `(reply) => { reply.value.unit.mark = { kind: "read", at: reply.value.unit.mark.at, reasons: ["the limits of this read"] }; return reply; }`,
    );
    await openRow(page, "Customers");
    assert.ok((await panel(page)).includes("the limits of this read"));
    await wire.unchange("object");
  });

  it("joined names are unambiguous, and the engine's own words are escaped", async () => {
    await openSearch(page, "gpj");
    const place = await page.eval(
      `[...document.querySelectorAll('#palette-list li')].findIndex(x => x.textContent.includes('javascript'))`,
    );
    for (let i = 0; i < place; i++) await page.press("ArrowDown");
    await page.press("Enter");
    await page.waitFor(`document.querySelector('.structure') && ${isOpen("javascript")}`, 6000);
    const text = await panel(page);
    assert.ok(text.includes("([first, second], [odd]]name] DESC)"), "index columns: " + text);
    const escaped = "SET\\u202ELLUN\\u0007";
    const lower = "set\\u202Ellun\\u0007";
    assert.ok(text.includes(`identity ${escaped}, ${escaped}`), "identity");
    assert.ok(text.includes(`${lower} ${lower}, delete`), "trigger timing and events");
    assert.ok(text.includes(`on update ${lower}`), "foreign key rules");
    assert.equal(
      await page.eval(`/[\\u202E\\u0007]/.test(document.getElementById('panel').textContent)`),
      false,
      "raw control in the open tab",
    );
  });
});

describe("Palettes with nothing to pick", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
  });
  after(async () => {
    await started?.stop();
  });

  it("arrows on an empty list select nothing, and Enter picks the first result once an event brings some", async () => {
    // Set up: a search that finds nothing yet.
    await wire.change("search", `(reply) => ({ ...reply, value: { ...reply.value, hits: [] } })`);
    await openSearch(page, "Customers");
    for (const key of ["ArrowDown", "PageDown", "Enter"]) await page.press(key);
    // Act: results arrive without typing, because the core reported a change.
    await wire.unchange("search");
    await page.core("setDatabaseSettings", {
      profile: "p-billing",
      database: "p-billing/billing",
      settings: { access: "", tag: "staging" },
    });
    await page.waitFor(
      `document.querySelector('#palette-list li[aria-selected=true]')?.textContent.includes('Customers')`,
      3000,
      "a selected hit",
    );
    await page.press("Enter");
    // Expect: it opens, and nothing failed on the way.
    await page.waitFor(isOpen("Customers"), 5000, "opened");
    assert.deepEqual(page.consoleErrors, []);
  });
});

describe("The TLS badge and the connection form", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
  });
  after(async () => {
    await started?.stop();
  });

  const addressHasFocus = `document.activeElement?.id === 'conn-address'`;

  it("an unverified certificate is named on the row, in the place row and on the form", async () => {
    assert.match(await rowWords(page, "edge-mac"), /^not verified/);
    await command(page, "Connection settings…", "edge-mac,");
    await page.waitFor(
      `document.querySelector('.place.here')?.textContent.includes('certificate not verified')`,
      2000,
      "said in the place row",
    );
    await page.waitFor(
      `document.querySelector('.connform .refusal')?.textContent.includes('Another server could answer')`,
    );
    assert.equal(
      await page.eval(
        `[...document.querySelectorAll('.trow')].filter(r => r.textContent.includes('not verified')).length`,
      ),
      1,
      "only that connection has the badge",
    );
  });

  it("a new connection starts with a free colour and glyph that follow the label until edited", async () => {
    await page.press("n", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.closest('.connform')`);
    const swatch = () =>
      page.eval(
        `[document.getElementById('conn-colour').value, document.getElementById('conn-glyph').value]`,
      );
    const used = (await page.core("connections")).value.map((c) => c.profile.colour);
    const [colour, glyph] = await swatch();
    assert.ok(colour && glyph && !used.includes(colour), `${colour} ${glyph}`);
    await page.eval(`document.getElementById('conn-label').focus()`);
    await page.type("payments");
    assert.equal((await swatch())[1], "P");
    await page.eval(`document.getElementById('conn-glyph').select()`);
    await page.type("Q7");
    await page.eval(
      `(() => { const label = document.getElementById('conn-label'); label.focus(); label.setSelectionRange(99, 99); })()`,
    );
    await page.type("-dev");
    assert.equal((await swatch())[1], "Q7", "an edited glyph was replaced");
  });

  it("a connection saved without touching colour or glyph is accepted", async () => {
    await page.press("w", ["Ctrl"]);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(addressHasFocus);
    await page.eval(`document.getElementById('conn-label').focus()`);
    await page.type("reports");
    await page.eval(`document.getElementById('conn-login').focus()`);
    await page.type("sa");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.getElementById('tree').textContent.includes('reports')`, 3000, "saved");
    await page.press("w", ["Ctrl"]);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(addressHasFocus);
    await page.eval(`document.getElementById('conn-label').focus()`);
    await page.type("payments-dev");
  });

  it("databases named by hand are saved as typed, and a port that is no number is refused", async () => {
    // Set up: a new connection with two names, one with a comma, and a third field left empty.
    await page.press("w", ["Ctrl"]);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(addressHasFocus);
    await page.eval(`document.getElementById('conn-label').focus()`);
    await page.type("by-hand");
    const focusField = (name) =>
      page.eval(
        `(() => { const field = document.getElementById('conn-${name}'); field.focus(); field.select(); })()`,
      );
    await focusField("login");
    await page.type("sa");
    await page.eval(`document.querySelector('.connform details:has(.named-databases) summary').focus()`);
    await page.press("Enter");
    for (const name of ["Sales,Archive", "Two words", ""]) {
      const fields = await page.eval(`document.querySelectorAll('.named-database input').length`);
      await pressButton(page, ".named-databases button", "Add a name");
      await page.waitFor(
        `document.activeElement === document.querySelectorAll('.named-database input')[${fields}]`,
        2000,
        "the new field has the focus",
      );
      await page.type(name);
    }
    await page.eval("document.getElementById('conn-only-named').click()");
    await page.eval(`(() => {
      const refresh = document.getElementById('conn-refresh');
      refresh.value = 'manual';
      refresh.dispatchEvent(new Event('change', { bubbles: true }));
    })()`);
    // Act and expect: the port is refused, and nothing is saved.
    const connection = async () =>
      (await page.core("connections")).value.find((c) => c.profile.label === "by-hand")?.profile;
    await focusField("port");
    await page.type("abc");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(
      `document.getElementById('hint-conn-port')?.textContent.includes('between 1 and 65535')`,
    );
    assert.equal(
      await page.eval(`document.getElementById('conn-port').getAttribute('aria-invalid')`),
      "true",
    );
    assert.equal(await connection(), undefined);
    // Act and expect: with a real port, both names are saved whole.
    await focusField("port");
    await page.type("1433");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.getElementById('tree').textContent.includes('by-hand')`, 3000, "saved");
    assert.deepEqual((await connection()).namedDatabases, ["Sales,Archive", "Two words"]);
    assert.equal((await connection()).onlyLoadNamed, true);
    assert.equal((await connection()).refreshMode, "manual");
  });

  it("a button the user has moved to keeps the focus, so Enter on Save is not lost", async () => {
    // Set up: one form closed and another opened in a window too busy to draw.
    // The delayed focus moves of both are then still to come.
    await page.eval(`(() => {
      window.heldFrames = [];
      window.realFrame = window.requestAnimationFrame;
      window.requestAnimationFrame = (draw) => window.heldFrames.push(draw);
    })()`);
    await page.press("w", ["Ctrl"]);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.connform')`);
    const saveButton = `[...document.querySelectorAll('.connform .dock button')].find((b) => b.textContent === 'Save only')`;
    // Act: a key and a move to the Save only button, while the window catches up.
    await page.press("Tab");
    await page.eval(`${saveButton}.focus()`);
    await page.eval(`(() => {
      window.requestAnimationFrame = window.realFrame;
      window.heldFrames.forEach((draw) => draw(0));
    })()`);
    await new Promise((resolve) => setTimeout(resolve, 200));
    // Expect: the button still has it.
    assert.ok(await page.eval(`document.activeElement === ${saveButton}`), await page.focused());
  });

  const passwordField = `document.getElementById('conn-password')`;

  it("the form does not move the focus once the user is in it, so a password lands in no other field", async () => {
    // Set up: a window too busy to draw, which delays the focus the form gives its first field.
    await page.press("w", ["Ctrl"]);
    await page.eval(`(() => {
      window.heldFrames = [];
      window.realFrame = window.requestAnimationFrame;
      window.requestAnimationFrame = (draw) => window.heldFrames.push(draw);
    })()`);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.connform')`);
    await new Promise((resolve) => setTimeout(resolve, 300)); // the form has asked for its focus by now
    // Act: click the password field and type, while the window catches up.
    await page.click("#conn-password");
    await page.type("sec");
    await page.eval(`(() => {
      window.requestAnimationFrame = window.realFrame;
      window.heldFrames.forEach((draw) => draw(0));
    })()`);
    await new Promise((resolve) => setTimeout(resolve, 200));
    await page.type("ret");
    // Expect: all of it in the password field.
    assert.equal(
      await page.eval(`document.getElementById('conn-address').value`),
      "127.0.0.1",
      "typed into the address",
    );
    assert.equal(await page.eval(`${passwordField}.value`), "secret");
    // Leave the form as the next test expects it.
    await page.press("w", ["Ctrl"]);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(addressHasFocus);
    await page.eval(`document.getElementById('conn-label').focus()`);
    await page.type("payments-dev");
  });

  it("a password stays after a refused save and is gone after a successful one", async () => {
    // Act: save without a login, which the core refuses.
    await page.eval(`${passwordField}.focus()`);
    await page.type("secret");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.querySelector('.connform [role=alert]')`, 3000, "refusal");
    assert.equal(await page.eval(`${passwordField}.value`), "secret");
    // Act: add the login and save again, which works.
    await page.eval(`document.getElementById('conn-login').focus()`);
    await page.type("sa");
    await pressButton(page, ".connform .dock button", "Save only");
    await page.waitFor(`document.getElementById('tree').textContent.includes('payments-dev')`, 3000, "saved");
    await page.waitFor(`${passwordField}.value === ''`, 3000, "password cleared");
  });

  it("what is typed while a save is under way is not sent to the connection being saved", async () => {
    await page.press("w", ["Ctrl"]);
    await page.press("n", ["Ctrl"]);
    await page.waitFor(addressHasFocus);
    await page.eval(`document.getElementById('conn-label').focus()`);
    await page.type("snapshot");
    await page.eval(`document.getElementById('conn-login').focus()`);
    await page.type("sa");
    await page.eval(`${passwordField}.focus()`);
    await page.type("first");
    // Act: Enter saves and connects; the answer to the save is held while more is typed.
    await wire.hold("saveConnection");
    await page.press("Enter");
    await wire.waitForHeld();
    await page.type("-second");
    const connectsBefore = (await wire.calls("connect")).length;
    await wire.release("saveConnection");
    await page.waitFor(
      `window.__wire.calls.filter((c) => c.method === 'connect').length > ${connectsBefore}`,
    );
    // Expect: the password that was saved, and the one typed since still in the form.
    assert.equal((await wire.calls("connect")).at(-1).password, "first");
    assert.equal(await page.eval(`${passwordField}.value`), "first-second");
  });

  it("the form says that another host or login needs its own password", async () => {
    await command(page, "Connection settings…", "staging-copy, 127");
    await page.waitFor(`document.getElementById('conn-label')?.value === 'staging-copy'`);
    const hint = () => page.text("#hint-conn-password");
    assert.doesNotMatch(await hint(), /not sent to another host/);
    await page.eval(`document.getElementById('conn-login').focus()`);
    await page.type("2");
    assert.match(await hint(), /not sent to another host or login/);
    await page.press("w", ["Ctrl"]);
  });

  it("a password stays after a refused connect, and is gone after closing the form or disconnecting", async () => {
    await command(page, "Connection settings…", "staging-copy, 127");
    await page.waitFor(`document.getElementById('conn-label')?.value === 'staging-copy'`);
    await page.eval(`${passwordField}.focus()`);
    await page.type("wrong");
    await wire.fail("connect");
    await page.press("Enter");
    await page.waitFor(`document.querySelector('.panel [role=alert]')`, 3000, "refusal");
    assert.equal(await page.eval(`${passwordField}.value`), "wrong");
    await page.press("w", ["Ctrl"]);
    await command(page, "Connection settings…", "staging-copy, 127");
    await page.waitFor(`document.getElementById('conn-label')?.value === 'staging-copy'`);
    assert.equal(await page.eval(`${passwordField}.value`), "");
    await page.eval(`${passwordField}.focus()`);
    await page.type("secret");
    await command(page, "Disconnect", "fleet-dev,"); // another connection: nothing to forget here
    assert.equal(await page.eval(`${passwordField}.value`), "secret");
    await page.core("connect", { profile: "p-staging", password: "x" });
    await page.waitFor(
      `!document.getElementById('tree').textContent.match(/staging-copy[^]{0,20}not connected/)`,
    );
    await command(page, "Disconnect", "staging-copy, 127");
    await page.waitFor(`${passwordField}.value === ''`, 3000, "password cleared by disconnecting");
  });
});

describe("Names for assistive technology, and the explorer's width", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
    await expandBilling(page);
  });
  after(async () => {
    await started?.stop();
  });

  /** The accessible names of all buttons inside an element, as far as they come from text or label. */
  const buttonNames = (selector) =>
    page.eval(
      `[...document.querySelectorAll(${JSON.stringify(selector + " button")})].map(b => b.getAttribute('aria-label') || b.textContent)`,
    );

  it("no two buttons in the explorer or of what there is to look at share a name", async () => {
    await command(page, "What to look at");
    await page.waitFor(`document.querySelector('.attention')`);
    await footOf(page, "qa-box");
    for (const place of [".explorer", ".attention"]) {
      const names = await buttonNames(place);
      assert.ok(names.length >= 2, place);
      assert.deepEqual(
        names.filter((name, i) => names.indexOf(name) !== i),
        [],
        place,
      );
      assert.deepEqual(
        names.filter((name) => ["Try again", "Review…", "Accept", "Connect"].includes(name)),
        [],
        place,
      );
    }
  });

  it("tabs point to their panel, and the panel is named by its tab", async () => {
    const links =
      await page.eval(`(() => { const on = document.querySelector('.tabs [role=tab][aria-selected=true]'); const panel = document.getElementById(on.getAttribute('aria-controls'));
      return { role: panel?.getAttribute('role'), named: panel?.getAttribute('aria-labelledby') === on.id && !!on.id, active: !!document.getElementById(document.getElementById('tree').getAttribute('aria-activedescendant')) }; })()`);
    assert.deepEqual(links, { role: "tabpanel", named: true, active: true });
  });

  it("the width stays inside the window after a restore, a resize and opening the details", async () => {
    // Set up: a width saved on a much wider screen.
    await page.eval(`localStorage.setItem('troth.explorerWidth', '5000')`);
    await page.goto(started.demo.url);
    await page.waitFor(`document.querySelectorAll('.trow').length >= 8`);
    const openTabWidth = () => page.eval(`document.getElementById('panel').clientWidth`);
    const fits = () => page.eval(`document.querySelector('.main').scrollWidth <= window.innerWidth`);
    assert.ok(
      (await openTabWidth()) >= 340 && (await fits()),
      "after the restore: " + (await openTabWidth()),
    );
    await page.send("Emulation.setDeviceMetricsOverride", {
      width: 1000,
      height: 800,
      deviceScaleFactor: 1,
      mobile: false,
    });
    await page.waitFor(`window.innerWidth === 1000`);
    await page.waitFor(
      `document.getElementById('panel').clientWidth >= 340`,
      2000,
      "room for the open tab after the resize",
    );
    await page.press("i", ["Ctrl"]);
    await page.waitFor(`document.querySelector('.details')`);
    assert.ok(
      (await openTabWidth()) >= 340 && (await fits()),
      "with details open: " + (await openTabWidth()),
    );
  });
});

describe("Whether a connection is read-only", { skip }, () => {
  let started, page, wire;
  before(async () => {
    started = await session();
    ({ page, wire } = started);
  });
  after(async () => {
    await started?.stop();
  });

  const setReadOnly = (isReadOnly) =>
    page.eval(`(() => {
      const box = document.getElementById('conn-read-only');
      if (box.checked !== ${isReadOnly}) box.click();
    })()`);
  const live = async () => (await page.core("connections")).value.find((c) => c.profile.id === "p-live");
  const allowsChanges = async () => !!(await live()).profile.allowChanges;
  const placeSays = (words) => `document.querySelector('.place.here')?.textContent.includes('${words}')`;

  it("allows changes only after a question, whose first answer changes nothing", async () => {
    await command(page, "Connection settings…", "live-main,");
    await page.waitFor(`document.getElementById('conn-label')?.value === 'live-main'`);
    assert.ok(await page.eval(`document.getElementById('conn-read-only').checked`));
    await setReadOnly(false);
    await pressButton(page, ".connform .dock button", "Save");
    await page.waitFor(`document.activeElement?.id === 'safe-answer'`);
    assert.match(await page.text(".question"), /Queries will be able to change data in live-main/);
    await page.press("Enter");
    await page.waitFor(`!document.querySelector('.question')`);
    assert.equal((await wire.calls("saveConnection")).length, 0);
    assert.equal(await allowsChanges(), false);
  });

  it("is saved without ending the session once the question is answered, and the tag stays", async () => {
    const connects = (await wire.calls("connect")).length;
    await pressButton(page, ".connform .dock button", "Save");
    await page.waitFor(`document.querySelector('.question')`);
    await pressButton(page, ".question button", "Allow changes");
    await page.waitFor(placeSays("changes allowed"));
    assert.equal(await allowsChanges(), true);
    assert.equal((await live()).profile.tag, "live", "a tag decides nothing and follows nothing");
    assert.equal((await wire.calls("connect")).length, connects);
  });

  it("becomes read-only again without a question", async () => {
    await setReadOnly(true);
    await pressButton(page, ".connform .dock button", "Save");
    await page.waitFor(placeSays("read-only"));
    assert.equal(await allowsChanges(), false);
  });

  it("a new tag changes neither what queries may do nor when the catalog is read", async () => {
    const before = (await live()).profile;
    await page.eval(`(() => {
      const field = document.getElementById('conn-tag');
      field.value = 'client A';
      field.dispatchEvent(new Event('input', { bubbles: true }));
    })()`);
    await pressButton(page, ".connform .dock button", "Save");
    await page.waitFor(placeSays("client A"));
    const after = (await live()).profile;
    assert.deepEqual(
      [after.allowChanges ?? false, after.refreshMode],
      [before.allowChanges ?? false, before.refreshMode],
    );
  });

  it("can be taken back after a database got a setting of its own", async () => {
    await command(page, "Queries: Allow changes, for Reporting only", "Reporting, live-main");
    await page.waitFor(`document.querySelector('.question')`);
    await pressButton(page, ".question button", "Allow changes");
    const own = async () => (await live()).databases.find((d) => d.name === "Reporting").ownAccess;
    const said = `document.querySelector('.messages').textContent.includes('Reporting: changes allowed now')`;
    await page.waitFor(said);
    assert.equal(await own(), "writable");
    await pressButton(page, ".messages button", "Undo");
    await page.waitFor(`!${said}`);
    await new Promise((resolve) => setTimeout(resolve, 300));
    assert.equal(await own(), "");
  });
});
