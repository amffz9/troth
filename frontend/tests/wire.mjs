// Stands between the window and the program in a test page: it can hold back
// answers, fail calls, change answers, or cut the program off altogether, and
// it records what the window asked for. The page's own core() helper passes
// untouched, so a test can always ask or tell the real fake core something,
// as a second user of the same database would.

/** Runs in the page. Kept as one function so it can be sent as text. */
export function installInPage() {
  const realFetch = window.fetch.bind(window);
  const wire = { calls: [], held: [], holding: {}, failures: {}, changes: {}, offline: false };
  window.__wire = wire;
  window.fetch = async (url, options) => {
    const call = JSON.parse(options.body).args;
    if (!call["call-id"].startsWith("w")) return realFetch(url, options); // the test's own call
    const isPoll = call.methodName.endsWith(".Events");
    const method = isPoll ? "events" : call.args[0];
    wire.calls.push({ method, args: isPoll ? null : call.args[1] });
    if (wire.offline) throw new TypeError("the program does not answer");
    if (wire.failures[method] > 0) {
      wire.failures[method]--;
      return new Response(JSON.stringify({ error: "made to fail by the test" }));
    }
    const response = await realFetch(url, options);
    let reply = await response.json();
    if (wire.offline) throw new TypeError("the program does not answer");
    if (wire.changes[method]) reply = wire.changes[method](reply) ?? reply;
    if (wire.holding[method]) await new Promise((release) => wire.held.push({ method, release }));
    return new Response(JSON.stringify(reply));
  };
}

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Puts the wire into a page that has loaded, and returns its controls. */
export async function wireInto(page) {
  await page.eval(`(${installInPage})()`);
  const heldCount = () => page.eval(`window.__wire.held.length`);
  const wire = {
    /** The arguments of every call of a method so far. */
    calls: (method) =>
      page.eval(`window.__wire.calls.filter(c => c.method === ${JSON.stringify(method)}).map(c => c.args)`),
    /** Makes the next calls of a method fail with an error from the program. */
    fail: (method, times = 1) =>
      page.eval(`void (window.__wire.failures[${JSON.stringify(method)}] = ${times})`),
    /** Changes every answer of a method. change is a page function taking the reply. */
    change: (method, change) =>
      page.eval(`void (window.__wire.changes[${JSON.stringify(method)}] = ${change})`),
    unchange: (method) => page.eval(`void (delete window.__wire.changes[${JSON.stringify(method)}])`),
    /** Holds back the answers of a method, after the core has given them. */
    hold: (method) => page.eval(`void (window.__wire.holding[${JSON.stringify(method)}] = true)`),
    waitForHeld: (count = 1) =>
      page.waitFor(`window.__wire.held.length >= ${count}`, 5000, count + " held answers"),
    /** Delivers held answers, the newest first, until the window asks for no more. */
    async releaseNewestFirst() {
      await pause(400); // let every request that will overlap be sent
      do {
        await page.eval(`window.__wire.held.pop()?.release()`);
        await pause(150);
      } while (await heldCount());
    },
    /** Stops holding a method and delivers what is held. */
    async release(method) {
      await page.eval(
        `(() => { const w = window.__wire; w.holding[${JSON.stringify(method)}] = false; for (const h of w.held.splice(0)) h.release(); })()`,
      );
    },
    /** Cuts the program off, polls in progress included, or brings it back. */
    offline: (on) => page.eval(`void (window.__wire.offline = ${on})`),
  };
  return wire;
}
