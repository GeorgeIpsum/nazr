import { expect, type Page } from "@playwright/test";

export interface Result {
  thumbmark: string;
  visitorId?: string;
  requestId?: string;
  components: Record<string, Record<string, unknown>>;
  info?: {
    visitor?: { isNew?: boolean; id?: string };
    classification?: unknown;
  };
  error?: unknown[];
}

export const endpoint = () => process.env.NAZR_E2E_ENDPOINT as string;
export const apiKey = () => process.env.NAZR_E2E_KEY as string;

/** The proxied-mode API behind the fake edge. Throws when unset, so a spec never falls back to endpoint(). */
export function proxiedEndpoint(): string {
  const ep = process.env.NAZR_E2E_PROXIED_ENDPOINT;
  if (!ep) throw new Error("NAZR_E2E_PROXIED_ENDPOINT is not set");
  return ep;
}

export async function openDemo(page: Page, ep: string = endpoint()): Promise<void> {
  await page.goto("/");
  await page.fill("#endpoint", ep);
  await page.fill("#apiKey", apiKey());
}

/** Clicks Run and returns the client's result once the run completes. */
export async function run(page: Page): Promise<Result> {
  await page.evaluate(() => {
    (window as unknown as { __nazrLast: unknown }).__nazrLast = null;
  });
  await page.click("#run");
  await page.waitForFunction(
    () => (window as unknown as { __nazrLast: unknown }).__nazrLast != null,
    undefined,
    { timeout: 30_000 },
  );
  const result = await page.evaluate(
    () => (window as unknown as { __nazrLast: Result }).__nazrLast,
  );
  expect(result.error ?? []).toEqual([]);
  expect(result.thumbmark).toMatch(/^[0-9a-f]{32}$/);
  return result;
}
