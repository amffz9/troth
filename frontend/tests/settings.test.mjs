// The window's own settings: what they change, and that they are still there
// after a restart.
import { after, before, describe, it } from "node:test";
import assert from "node:assert/strict";
import { command, expandBilling, isOpen, openRow, session, skip } from "./scene.mjs";

describe("The theme", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => started?.stop());

  /** Light or dark, judged by what is drawn and not by what is set. */
  const drawn = () =>
    page.eval(`(() => {
      const [red, green, blue] = getComputedStyle(document.querySelector('.work')).backgroundColor.match(/\\d+/g).map(Number);
      return red + green + blue > 380 ? 'light' : 'dark';
    })()`);
  const reload = async () => {
    await page.goto(started.demo.url);
    await page.waitFor(`document.querySelectorAll('.trow').length >= 8`);
  };

  it("follows the system until one is chosen", async () => {
    await page.theme(false);
    assert.equal(await drawn(), "light");
    await page.theme(true);
    assert.equal(await drawn(), "dark");
  });

  it("stays as chosen, whatever the system does, also after a restart", async () => {
    await page.theme(false);
    await command(page, "Theme: Dark");
    await page.waitFor(`document.documentElement.dataset.theme === 'dark'`);
    assert.equal(await drawn(), "dark");
    await reload();
    assert.equal(await drawn(), "dark");
    await page.theme(true);
    await command(page, "Theme: Light");
    await page.waitFor(`document.documentElement.dataset.theme === 'light'`);
    assert.equal(await drawn(), "light");
  });

  it("follows the system again when that is chosen", async () => {
    await command(page, "Theme: Same as the system");
    await page.waitFor(`!document.documentElement.dataset.theme`);
    assert.equal(await drawn(), "dark");
    await page.theme(false);
    assert.equal(await drawn(), "light");
  });

  it("ignores stored settings that nobody can choose", async () => {
    await page.eval(`localStorage.setItem('troth.settings', '{"theme":"<b>","density":7,"showDev":"yes"}')`);
    await reload();
    assert.equal(await page.eval(`document.documentElement.dataset.theme ?? ''`), "");
    assert.equal(await page.eval(`document.querySelector('.trow').offsetHeight`), 30);
  });
});

describe("The settings page", { skip }, () => {
  let started;
  before(async () => (started = await session()));
  after(async () => started?.stop());

  it("is used by keyboard, and each choice takes effect at once", async () => {
    const { page } = started;
    await page.press(",", ["Ctrl"]);
    await page.waitFor(`!!document.querySelector('.segments')`, 2000, "the settings");
    assert.equal(await page.text(".tabs .tab.on .tab-name"), "Settings");
    await page.eval(`document.querySelector('[name=density]:checked').focus()`);
    await page.press("ArrowLeft");
    await page.waitFor(`document.querySelector('.trow').offsetHeight === 24`, 2000, "compact rows");
    await page.press("ArrowRight");
    await page.waitFor(`document.querySelector('.trow').offsetHeight === 30`, 2000, "roomy rows");
    await page.eval(`document.querySelector('[name=theme]:checked').focus()`);
    await page.press("ArrowRight");
    await page.waitFor(`document.documentElement.dataset.theme === 'light'`, 2000, "the light theme");
    // Expect: asking for the settings again shows the same tab.
    await page.press(",", ["Ctrl"]);
    assert.equal(await page.eval(`document.querySelectorAll('.tabs .tab').length`), 1);
  });

  it("lets Troth end with its window", async () => {
    const { page } = started;
    const box = `[...document.querySelectorAll('#settings-background label')].find(label => label.textContent.includes('Keep Troth running'))`;
    const isChecked = `${box}.querySelector('input').checked`;
    await page.eval(`${box}.click()`);
    await page.waitFor(`!${isChecked}`, 2000, "the choice taken");
    assert.equal((await page.core("background")).value.staysRunning, false);
    await page.eval(`${box}.click()`);
    await page.waitFor(isChecked, 2000, "the choice taken back");
    // Expect: the demo offers no start at sign-in, for nothing is to start it.
    assert.doesNotMatch(await page.text("#settings-background"), /sign in/i);
  });

  it("hands over that closing the window quits Troth, which an older Troth had the window keep", async () => {
    // Set up: a program that was never told, and the window's settings of before.
    const demo = await session();
    try {
      await demo.page.eval(`localStorage.setItem('troth.settings', '{"theme":"dark","staysRunning":false}')`);
      await demo.page.goto(demo.demo.url);
      await demo.page.waitFor(`document.querySelectorAll('.trow').length >= 8`);
      const isHandedOver = async () => (await demo.page.core("background")).value.staysRunningChosen;
      for (let tries = 0; !(await isHandedOver()) && tries < 40; tries++)
        await new Promise((resolve) => setTimeout(resolve, 50));
      const { value } = await demo.page.core("background");
      assert.deepEqual([value.staysRunning, value.staysRunningChosen], [false, true]);
    } finally {
      await demo.stop();
    }
  });

  it("says which build this is, and the demo does not check for a newer one", async () => {
    const { page } = started;
    await command(page, "About Troth");
    await page.waitFor(`document.activeElement?.id === 'settings-about'`, 2000, "the About section");
    const about = await page.text("#settings-about");
    assert.match(about, /Version\s*dev \(demo data\)/);
    assert.match(about, /System\s*\w+ \w+/);
    assert.match(about, /The demo connects to nothing/);
    assert.equal(await page.eval(`!!document.querySelector('#settings-about input[type=checkbox]')`), false);
  });
});

describe("A narrow window", { skip }, () => {
  let started;
  before(async () => {
    started = await session();
    await resizeTo(740);
  });
  after(async () => started?.stop());

  const resizeTo = async (width) => {
    const metrics = { width, height: 600, deviceScaleFactor: 1, mobile: false };
    await started.page.send("Emulation.setDeviceMetricsOverride", metrics);
  };
  const explorerShows = `document.querySelector('.explorer').checkVisibility({ visibilityProperty: true })`;

  it("lays the explorer over the page, and it makes room for what is chosen in it", async () => {
    const { page } = started;
    await page.waitFor(`!${explorerShows}`, 2000, "the page has the window");
    await page.press("1", ["Ctrl"]);
    await page.waitFor(`document.activeElement?.id === 'tree'`, 2000, "the explorer, by its key");
    await expandBilling(page);
    await openRow(page, "Orders");
    await page.waitFor(isOpen("dbo.Orders"), 5000, "Orders");
    await page.waitFor(`!${explorerShows}`, 2000, "the explorer is gone");
    assert.equal(await page.eval(`document.activeElement.closest('#panel') !== null`), true);
  });

  it("opens the explorer by its button, and Escape closes it", async () => {
    const { page } = started;
    await page.click("#toggle-explorer");
    await page.waitFor(`document.activeElement?.id === 'tree'`, 2000, "the explorer");
    await page.press("Escape");
    await page.waitFor(`!${explorerShows}`, 2000, "closed");
  });

  it("has it beside the page again when there is room", async () => {
    const { page } = started;
    await resizeTo(1100);
    await page.waitFor(explorerShows, 2000, "the explorer");
    assert.equal(await page.eval(`!!document.getElementById('toggle-explorer')`), false);
  });
});

describe("The settings page", { skip }, () => {
  let started, page;
  before(async () => {
    started = await session();
    page = started.page;
  });
  after(async () => started?.stop());

  /** The titles of the groups that show. */
  const shown = () =>
    page.eval(
      `[...document.querySelectorAll('.settings-page .group')].filter(g => g.checkVisibility()).map(g => g.querySelector('legend').textContent)`,
    );

  it("is searched from the command palette, by the words people use", async () => {
    await command(page, "Find a setting…");
    await page.waitFor(`document.activeElement?.id === 'settings-search'`, 3000, "the search");
    const all = await shown();
    assert.ok(all.length >= 7, all.join());
    await page.type("dark mode");
    await page.waitFor(
      `document.querySelector('.settings-search [role=status]').textContent === '1 group of settings'`,
    );
    assert.deepEqual(await shown(), ["Appearance"]);
    assert.ok((await page.eval(`CSS.highlights.get('found').size`)) >= 1, "the word is marked");
    await page.press("Escape");
    await page.waitFor(`document.getElementById('settings-search').value === ''`);
    assert.deepEqual(await shown(), all);
    await page.type("xyzzy");
    await page.waitFor(
      `document.querySelector('.settings-page').textContent.includes('No setting has these words.')`,
    );
    assert.deepEqual(await shown(), []);
    await page.press("Escape");
  });

  it("shows the section a link names, also when the search hides it", async () => {
    const search = `document.getElementById('settings-search')`;
    const press = (label) =>
      page.eval(
        `[...document.querySelectorAll('.settings-nav a')].find(a => a.textContent === '${label}').click()`,
      );
    const goesTo = (id) => page.waitFor(`document.activeElement?.id === '${id}'`, 3000, id);
    for (const words of ["dark mode", "xyzzy"]) {
      await page.eval(`${search}.focus()`);
      await page.type(words);
      await page.waitFor(`document.getElementById('settings-editors').hidden`);
      await press("Editors");
      await goesTo("settings-editors");
      assert.equal(await page.eval(`${search}.value`), "");
      assert.ok((await shown()).includes("Editors"));
    }
    // A search that shows the section stays, and the keyboard does the same as the mouse.
    await page.eval(`${search}.focus()`);
    await page.type("dark mode");
    await page.waitFor(`document.getElementById('settings-editors').hidden`);
    await press("Appearance");
    await goesTo("settings-appearance");
    assert.equal(await page.eval(`${search}.value`), "dark mode");
    await page.eval(
      `[...document.querySelectorAll('.settings-nav a')].find(a => a.textContent === 'About').focus()`,
    );
    await page.press("Enter");
    await goesTo("settings-about");
    assert.equal(await page.eval(`${search}.value`), "");
  });

  it("marks what was changed, and puts it back", async () => {
    const back = `[...document.querySelectorAll('.setting .btn')]`;
    assert.equal(await page.eval(`${back}.length`), 0);
    await page.eval(`document.querySelector('.settings-page input[value=compact]').click()`);
    await page.waitFor(`${back}.length === 1`, 3000, "the way back");
    assert.equal(await page.eval(`${back}[0].ariaLabel`), "Reset to Roomy: Interface spacing");
    await page.eval(`${back}[0].click()`);
    await page.waitFor(`${back}.length === 0 && document.documentElement.dataset.density === 'roomy'`);
  });
});
