// Steps and looks that tests of the query page share. See scene.mjs for the rest.

export const editor = (selector) =>
  `document.getElementById('sql-editor').shadowRoot.querySelector(${JSON.stringify(selector)})`;

export const textIn = (page) =>
  page.eval(
    `[...${editor(".cm-content")}.querySelectorAll('.cm-line')].map(line => line.textContent).join('\\n')`,
  );

/** The suggestions that are shown, the marked one with a star. */
export const suggestions = (page) =>
  page.eval(`[...(${editor(".cm-tooltip-autocomplete")}?.querySelectorAll('li[role=option]') ?? [])].map(option =>
    (option.hasAttribute('aria-selected') ? '*' : '') + option.querySelector('.cm-completionLabel').textContent)`);

export const waitForSuggestion = async (page, label) =>
  page.waitFor(
    `[...(${editor(".cm-tooltip-autocomplete")}?.querySelectorAll('li[role=option]') ?? [])].some(option => option.querySelector('.cm-completionLabel').textContent === ${JSON.stringify(label)})`,
    4000,
    `suggestion ${label} (there are: ${await suggestions(page)})`,
  );

export const tabs = (page) =>
  page.eval(`[...document.querySelectorAll('.tabs .tab')].map(tab =>
    (tab.classList.contains('preview') ? '~' : '') + tab.querySelector('.tab-name').textContent)`);

export const editorHasFocus = (page) =>
  page.waitFor(`document.activeElement?.id === 'sql-editor'`, 3000, "focus in the text");

/** Opens a query for a database from its row in the explorer. */
export async function newQuery(page, database = "Billing") {
  const before = (await tabs(page)).length;
  await page.rowKey(database, null, { exact: true });
  await page.press("q", ["Ctrl"]);
  await page.waitFor(`document.querySelectorAll('.tabs .tab').length !== ${before} || ${before} === 0`);
  await editorHasFocus(page);
}

/** Replaces the whole text, without taking a suggestion. */
export async function write(page, text) {
  await page.press("2", ["Ctrl"]); // the focus may be in the results
  await editorHasFocus(page);
  await page.press("a", ["Ctrl"]);
  await page.type(text);
}

const lastRun = `Number(document.querySelector('.run-end')?.dataset.run ?? 0)`;

/** Runs the text of the open query, and waits until that run has ended. */
export async function run(page, text) {
  if (text !== undefined) await write(page, text);
  const before = await page.eval(lastRun);
  await page.press("Enter", ["Ctrl"]);
  await page.waitFor(
    `${lastRun} > ${before} && document.querySelector('.run-end').textContent`,
    8000,
    "the end of the run",
  );
}

export const resultTabs = (page) =>
  page.eval(
    `[...document.querySelectorAll('.result-choices button')].map(b => b.textContent.replace(/\\s+/g, ' ').trim())`,
  );

export const cells = (page, row) =>
  page.eval(
    `[...document.querySelector('.result-grid tr[aria-rowindex="${row + 1}"]').querySelectorAll('td')].map(cell => cell.textContent)`,
  );
