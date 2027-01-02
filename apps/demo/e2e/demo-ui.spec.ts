import { execFileSync } from "node:child_process";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { apiKey, endpoint, openDemo, proxiedEndpoint, run } from "./helpers";

// The demo page's own UI: what it renders from a result, what it keeps in local
// storage, and what its buttons do. The other specs read the client's result
// object and leave the page unchecked.

interface Readyz {
  version: string;
  tls_mode: string;
  sources: Record<string, { loaded: boolean }>;
}

const panel = (page: Page, title: string): Locator =>
  page.locator("section.panel").filter({ has: page.locator("h2", { hasText: title }) });

/** The <dd> text beside a <dt> in the "Thumbmark and visitor" panel. */
const visitorField = (page: Page, name: string): Locator =>
  panel(page, "Thumbmark and visitor").locator(`dt:text-is("${name}") + dd`);

const storageKeys = (page: Page): Promise<string[]> =>
  page.evaluate(() => Object.keys(localStorage).sort());

/** Waits until the page has rendered the result the last run() returned. */
async function expectRendered(page: Page, requestId: string | undefined): Promise<void> {
  expect(requestId).toBeTruthy();
  await expect(visitorField(page, "requestId")).toHaveText(requestId as string);
}

test("the banner shows what /readyz reports", async ({ page, request }) => {
  const ready = (await (await request.get(`${endpoint()}/readyz`)).json()) as Readyz;
  // global-setup builds the binary with the package script, which stamps this
  // version. A binary left from an older build, or one built without the
  // script, reports something else.
  const describe = execFileSync("git", ["describe", "--tags", "--always"], {
    cwd: dirname(fileURLToPath(import.meta.url)),
  })
    .toString()
    .trim();
  expect(ready.version).toBe(describe);
  expect(ready.tls_mode).toBe("terminate");

  await openDemo(page);
  const banner = page.locator("#banner");
  await expect(banner.locator(".chip.neutral")).toHaveText([
    `version ${ready.version}`,
    "tls_mode terminate",
  ]);
  const sources = Object.entries(ready.sources);
  expect(sources.length).toBeGreaterThan(0);
  await expect(banner.locator(".chip:not(.neutral)")).toHaveText(
    sources.map(([name, s]) => `${name}: ${s.loaded ? "loaded" : "not loaded"}`),
  );
  await expect(page.locator("#output")).toContainText("Press Run.");

  // Terminate mode sees the TLS handshake, so a result carries no warning.
  await run(page);
  await expect(page.locator("#thumbmark")).toBeVisible();
  await expect(page.locator("#tls-warning")).toHaveCount(0);
  await expect(page.locator("#error-panel")).toHaveCount(0);
});

test("the banner reports an endpoint that does not answer", async ({ page }) => {
  await page.goto("/");
  const chips = page.locator("#banner .chip");
  // Let the request to the form's default endpoint finish first: the page keeps
  // whichever /readyz answer arrives last.
  await expect(chips.first()).toBeVisible();
  // The discard port: browsers refuse to fetch from it, and nothing listens there.
  await page.fill("#endpoint", "http://127.0.0.1:9");
  await page.locator("#endpoint").blur();
  await expect(chips).toHaveCount(1);
  await expect(chips).toHaveClass(/\bbad\b/);
  await expect(chips).toHaveText(/^readyz unavailable \(.+\)$/);
});

test("a proxied API without a TLS component gets the TLS warning", async ({ page }) => {
  await openDemo(page, proxiedEndpoint());
  const result = await run(page);
  expect(result.components.tls).toBeUndefined();
  await expect(page.locator("#banner .chip.neutral")).toContainText(["tls_mode proxied"]);
  await expect(page.locator("#tls-warning")).toHaveText(
    "TLS fingerprint unavailable (plain/proxied mode or proxy in front)",
  );
});

test("a result is rendered, and a second run shows no difference", async ({ page }) => {
  await openDemo(page);
  const first = await run(page);
  await expectRendered(page, first.requestId);

  await expect(page.locator("#thumbmark")).toHaveText(first.thumbmark);
  await expect(visitorField(page, "visitorId")).toHaveText(first.visitorId as string);
  await expect(visitorField(page, "isNew")).toHaveText(String(first.info?.visitor?.isNew));

  // Server components are split from the client's by key.
  const serverKeys = ["tls", "h2", "header", "ip"];
  const keys = Object.keys(first.components);
  const top = (title: string) => panel(page, title).locator(":scope > details.tree > summary");
  await expect(top("Server components")).toHaveText(
    keys.filter((k) => serverKeys.includes(k)).map((k) => new RegExp(`^${k} \\(\\d+\\)$`)),
  );
  await expect(top("Client components")).toHaveText(
    keys.filter((k) => !serverKeys.includes(k)).map((k) => new RegExp(`^${k} \\(\\d+\\)$`)),
  );
  expect(keys).toEqual(expect.arrayContaining(["tls", "h2", "header", "system"]));

  // performance: true, so the timing table has a row per timed step.
  expect(await panel(page, "Timing").locator("tr").count()).toBeGreaterThan(1);
  await expect(page.locator("#classification .chip").first()).toBeVisible();
  // textContent: the <details> is closed, so the <pre> has no rendered text.
  expect(JSON.parse((await page.locator("#raw pre").textContent()) as string)).toEqual(first);

  const diff = panel(page, "Diff vs previous run");
  await expect(diff).toContainText("No previous run.");

  const second = await run(page);
  await expectRendered(page, second.requestId);
  expect(second.requestId).not.toBe(first.requestId);
  expect(second.components).toEqual(first.components);
  await expect(diff).toContainText("No differences in components.");
  await expect(diff).not.toContainText("No previous run.");
  await expect(diff.locator("ul.diff")).toHaveCount(0);
});

test("the diff panel lists a component that changed since the stored result", async ({ page }) => {
  await openDemo(page);
  const first = await run(page);
  await expectRendered(page, first.requestId);

  // Edit the stored result: the page reads it on load as the previous run.
  await page.evaluate(() => {
    const stored = JSON.parse(localStorage.getItem("nazr_demo_lastResult") as string);
    stored.components.system.platform = "not the real platform";
    stored.components.gone = { a: 1 };
    delete stored.components.tls.ja4;
    localStorage.setItem("nazr_demo_lastResult", JSON.stringify(stored));
  });
  await page.reload();
  const second = await run(page);
  await expectRendered(page, second.requestId);
  expect(second.thumbmark).toBe(first.thumbmark);

  const diff = panel(page, "Diff vs previous run");
  await expect(diff.locator("h3")).toHaveText(["added (1)", "removed (1)", "changed (1)"]);
  await expect(diff.locator("ul.diff.added li")).toHaveText(["tls.ja4"]);
  await expect(diff.locator("ul.diff.removed li")).toHaveText(["gone.a"]);
  await expect(diff.locator("ul.diff.changed li")).toHaveText(["system.platform"]);
  await expect(diff).not.toContainText("No differences in components.");
});

test("a reload restores the endpoint, the key and the last result", async ({ page }) => {
  await openDemo(page);
  const first = await run(page);
  await expectRendered(page, first.requestId);
  expect(await storageKeys(page)).toEqual(
    expect.arrayContaining(["nazr_demo_apiKey", "nazr_demo_endpoint", "nazr_demo_lastResult"]),
  );

  await page.reload();
  await expect(page.locator("#endpoint")).toHaveValue(endpoint());
  await expect(page.locator("#apiKey")).toHaveValue(apiKey());
  // Rendered from local storage: Run has not been pressed on this page.
  expect(
    await page.evaluate(() => (window as unknown as { __nazrLast: unknown }).__nazrLast),
  ).toBeNull();
  await expectRendered(page, first.requestId);
  await expect(page.locator("#thumbmark")).toHaveText(first.thumbmark);
  await expect(panel(page, "Diff vs previous run")).toContainText("No previous run.");
  // The banner comes from the restored endpoint, not the form's default.
  await expect(page.locator("#banner .chip.neutral")).toContainText(["tls_mode terminate"]);

  // The restored result is the previous run for the next one.
  const second = await run(page);
  await expectRendered(page, second.requestId);
  await expect(panel(page, "Diff vs previous run")).toContainText("No differences in components.");
});

test("Clear visitor removes the client's keys and keeps the demo's", async ({ page }) => {
  await openDemo(page);
  await expect(page.locator("#clear-note")).toHaveText("");
  const first = await run(page);
  await expectRendered(page, first.requestId);

  const before = await storageKeys(page);
  const clientKeys = before.filter((k) => k.startsWith("thumbmark_"));
  expect(clientKeys).toContain("thumbmark_visitor_id");
  expect(await page.evaluate(() => localStorage.getItem("thumbmark_visitor_id"))).toBe(
    first.visitorId,
  );

  await page.click("#clear");
  await expect(page.locator("#clear-note")).toHaveText(`Removed ${clientKeys.length} key(s)`);
  expect(await storageKeys(page)).toEqual(before.filter((k) => !k.startsWith("thumbmark_")));
  expect(await storageKeys(page)).toEqual(
    expect.arrayContaining(["nazr_demo_apiKey", "nazr_demo_endpoint", "nazr_demo_lastResult"]),
  );
  // The result on the page stays.
  await expect(page.locator("#thumbmark")).toHaveText(first.thumbmark);

  await page.click("#clear");
  await expect(page.locator("#clear-note")).toHaveText("Removed 0 key(s)");

  // With no stored id the client sends none. The server then finds the visitor
  // by thumbmark (inside NAZR_VISITOR_MATCH_WINDOW), so the id comes back and
  // the visitor is not new.
  const second = await run(page);
  await expectRendered(page, second.requestId);
  expect(second.thumbmark).toBe(first.thumbmark);
  expect(second.visitorId).toBe(first.visitorId);
  await expect(visitorField(page, "isNew")).toHaveText("false");
  expect(await page.evaluate(() => localStorage.getItem("thumbmark_visitor_id"))).toBe(
    first.visitorId,
  );
});

test("a rejected key shows the error panel and no result", async ({ page }) => {
  await openDemo(page);
  await page.fill("#apiKey", "nzr_not_a_real_key");
  await page.click("#run");
  const error = page.locator("#error-panel");
  await expect(error.locator("p")).toHaveText([
    "api_unauthorized: Unauthorized: check the key and allowed origins",
  ]);
  await expect(page.locator("#thumbmark")).toHaveCount(0);
  await expect(page.locator("#output")).not.toContainText("Running...");

  // A good key afterwards clears the panel.
  await page.fill("#apiKey", apiKey());
  const result = await run(page);
  await expectRendered(page, result.requestId);
  await expect(error).toHaveCount(0);
  // The rejected run is not a previous run to diff against.
  await expect(panel(page, "Diff vs previous run")).toContainText("No previous run.");
});

test("the simple-request box disables the key field and shows its note", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("#apiKey")).toBeEnabled();
  await expect(page.locator("#simple-note")).toBeHidden();

  await page.check("#simple");
  await expect(page.locator("#apiKey")).toBeDisabled();
  await expect(page.locator("#simple-note")).toBeVisible();
  await expect(page.locator("#simple-note")).toContainText("no key is sent");

  await page.uncheck("#simple");
  await expect(page.locator("#apiKey")).toBeEnabled();
  await expect(page.locator("#simple-note")).toBeHidden();
});
