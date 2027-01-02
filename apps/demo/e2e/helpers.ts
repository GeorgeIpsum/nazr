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

/** The stock ThumbmarkJS versions that `public/e2e/stock-client.html` can load. */
export const STOCK_VERSIONS = ["1.12.0", "1.14.0"] as const;
export type StockVersion = (typeof STOCK_VERSIONS)[number];

export interface StockRun {
  /** Status of this load's own `POST <endpoint>/thumbmark`. */
  status: number;
  /** The JSON body the stock client posted. */
  body: Record<string, unknown>;
  result?: {
    thumbmark?: string;
    visitorId?: string;
    info?: { classification?: unknown };
  };
  error?: string;
}

/**
 * Loads the stock client page for one version and waits for its own API call.
 * The response is awaited, so a cached answer cannot stand in for a request.
 */
export async function loadStock(page: Page, version: string, ep: string): Promise<StockRun> {
  const apiResponse = page.waitForResponse(
    (r) => r.url() === `${ep}/thumbmark` && r.request().method() === "POST",
  );
  const q = new URLSearchParams({ key: apiKey(), endpoint: ep, v: version });
  await page.goto(`/e2e/stock-client.html?${q}`);
  await page.waitForFunction(
    () => (window as unknown as { __stockDone: boolean }).__stockDone,
    undefined,
    { timeout: 30_000 },
  );
  const state = await page.evaluate(() => {
    const w = window as unknown as { __stockResult?: StockRun["result"]; __stockError?: string };
    return { result: w.__stockResult, error: w.__stockError };
  });
  expect(state.error).toBeUndefined();
  const response = await apiResponse;
  return {
    status: response.status(),
    body: response.request().postDataJSON() as Record<string, unknown>,
    ...state,
  };
}
