import { expect, test } from "@playwright/test";
import { loadStock, openDemo, proxiedEndpoint, run, STOCK_VERSIONS } from "./helpers";

// Property 1 of the design (section 8.6): the server hashes exactly the components it returns.
test("proxied mode behind an edge: server thumbmark equals the in-page hash", async ({
  page,
  browserName,
}) => {
  await openDemo(page, proxiedEndpoint());
  const first = await run(page);

  const local = await page.evaluate(() => {
    const w = window as unknown as {
      __nazr: { stableStringify: (v: unknown) => string; hash: (s: string) => string };
      __nazrLast: { components: unknown };
    };
    return w.__nazr.hash(w.__nazr.stableStringify(w.__nazrLast.components));
  });
  expect(local).toBe(first.thumbmark);

  // The cloudfront preset keeps the edge JA4 out of the hash. An edge sends no HTTP/2 fingerprint.
  expect(first.components.tls).toBeUndefined();
  expect(first.components.h2).toBeUndefined();
  // header.order is the viewer's order as the edge reported it: lowercase, no edge-added names.
  const order = (first.components.header as { order?: string[] }).order ?? [];
  // Only a trusted edge report names host: Go keeps it out of the headers the sorted fallback uses.
  expect(order).toContain("host");
  // Host is also the first line every browser here writes, except WebKit on Linux:
  // libsoup writes it after the request's own headers.
  if (!(browserName === "webkit" && process.platform === "linux")) expect(order[0]).toBe("host");
  expect(order).toContain("user-agent");
  expect(order).toEqual(order.map((n) => n.toLowerCase()));
  expect(order.filter((n) => n.startsWith("cloudfront-") || n === "x-origin-verify")).toEqual([]);

  const second = await run(page);
  expect(second.thumbmark).toBe(first.thumbmark);
  expect(second.visitorId).toBeTruthy();
  expect(second.visitorId).toBe(first.visitorId);
  expect(second.info?.visitor?.isNew).toBe(false);
});

// Property 2: the stock client keeps working by setting only its endpoint.
for (const version of STOCK_VERSIONS) {
  test(`proxied mode behind an edge: stock upstream ThumbmarkJS ${version} works`, async ({
    page,
  }) => {
    // Not named `run`: that is the helper the first test imports.
    const stock = await loadStock(page, version, proxiedEndpoint());
    expect(stock.status).toBe(200);
    expect(stock.body.version).toBe(version);
    expect(stock.result?.thumbmark).toMatch(/^[0-9a-f]{32}$/);
    expect(stock.result?.visitorId).toBeTruthy();
    expect(stock.result?.info?.classification).toBeTruthy();
  });
}
