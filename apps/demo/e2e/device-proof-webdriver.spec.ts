import { expect, test } from "@playwright/test";
import { apiKey, endpoint } from "./helpers";

// The stock `test`, which hides nothing: every Playwright browser then sets
// navigator.webdriver, which classifies as a bot, so the server answers with a
// fingerprint and issues no token.
test("no verdict, no silence", async ({ page }) => {
  const q = new URLSearchParams({ key: apiKey(), endpoint: endpoint() });
  await page.goto(`/device-proof.html?${q}`);
  expect(await page.evaluate(() => navigator.webdriver)).toBe(true);

  const proof = await page.evaluate(() =>
    (window as unknown as { __nazrGetProof: () => Promise<unknown> }).__nazrGetProof(),
  );
  expect(proof).toMatchObject({
    source: "frame",
    fingerprint: expect.stringMatching(/^[0-9a-f]{32}$/),
  });
  expect(proof).not.toHaveProperty("token");
  expect(proof).not.toHaveProperty("visitorId");
});
