import { expect, test } from "@playwright/test";
import { apiKey, endpoint, loadStock, STOCK_VERSIONS } from "./helpers";

for (const version of STOCK_VERSIONS) {
  test(`stock upstream ThumbmarkJS ${version} works against the API`, async ({ page }) => {
    const urls: string[] = [];
    page.on("request", (r) => urls.push(r.url()));

    const run = await loadStock(page, version, endpoint());

    expect(run.status).toBe(200);
    expect(run.result?.thumbmark).toMatch(/^[0-9a-f]{32}$/);
    expect(run.result?.visitorId).toBeTruthy();
    expect(run.result?.info?.classification).toBeTruthy();

    expect(run.body.version).toBe(version);
    const observations = run.body.observations as { v?: unknown } | undefined;
    if (version === "1.12.0") {
      expect(observations).toBeUndefined();
    } else {
      // The field nazr ignores was really sent.
      expect(observations?.v).toBe(1);
    }

    expect(
      urls.some((u) => u.includes(`cdn.jsdelivr.net/npm/@thumbmarkjs/thumbmarkjs@${version}/`)),
    ).toBe(true);
    // Nothing went to the hosted API or any other thumbmarkjs.com host.
    expect(
      urls.filter((u) => {
        const host = new URL(u).hostname;
        return host === "thumbmarkjs.com" || host.endsWith(".thumbmarkjs.com");
      }),
    ).toEqual([]);
  });
}

// The upstream range v1.12.0..v1.14.0 has no hash break: one browser, one key, one thumbmark.
test("stock upstream ThumbmarkJS 1.12.0 and 1.14.0 give the same thumbmark and visitor", async ({
  page,
}) => {
  const older = await loadStock(page, "1.12.0", endpoint());
  const newer = await loadStock(page, "1.14.0", endpoint());

  expect(older.status).toBe(200);
  expect(newer.status).toBe(200);
  expect(older.body.version).toBe("1.12.0");
  expect(newer.body.version).toBe("1.14.0");

  expect(older.result?.thumbmark).toMatch(/^[0-9a-f]{32}$/);
  expect(newer.result?.thumbmark).toBe(older.result?.thumbmark);
  // The client hash, taken before the server adds its components, agrees as well.
  expect(newer.body.clientHash).toBe(older.body.clientHash);
  // Both versions keep the visitor id under the same storage key.
  expect(older.result?.visitorId).toBeTruthy();
  expect(newer.result?.visitorId).toBe(older.result?.visitorId);
});

test("the stock client page loads no version outside its table", async ({ page }) => {
  const urls: string[] = [];
  page.on("request", (r) => urls.push(r.url()));
  for (const v of ["1.13.0", "latest", "1.14.0/../../../evil@1.0.0", ""]) {
    const q = new URLSearchParams({ key: apiKey(), endpoint: endpoint(), v });
    await page.goto(`/e2e/stock-client.html?${q}`);
    await page.waitForFunction(() => (window as unknown as { __stockDone: boolean }).__stockDone);
    const error = await page.evaluate(
      () => (window as unknown as { __stockError?: string }).__stockError,
    );
    expect(error).toContain("unsupported stock client version");
  }
  expect(urls.filter((u) => !u.startsWith("http://localhost:4173/"))).toEqual([]);
});
