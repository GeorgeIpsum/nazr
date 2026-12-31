import { expect, type Page } from "@playwright/test";
import { apiKey, endpoint } from "./helpers";
// This `test` hides navigator.webdriver: a "pass" (and so a token) needs that.
import { admin, e2eKeyId, siteverify, test, verifyJwt } from "./widget-helpers";

// The widget nonce is the challenge id, a ULID.
const ULID = /^[0-9A-HJKMNP-TV-Z]{26}$/;

interface WidgetSummary {
  window_days: number;
  reports: number;
  matched: number;
  unmatched: number;
  ip_mismatch: number;
  ja4_mismatch: number;
  ja4_unknown: number;
  ua_mismatch: number;
  pass: number;
  inconclusive: number;
  pow_failed: number;
  interactive: number;
  interactive_failed: number;
  verified: number;
  replayed: number;
}

/**
 * The key's summary. Its counters add up over every test and every browser project of
 * a run, so a test reads it before it starts and asserts on what its own visit added.
 */
function widgetSummary(): WidgetSummary {
  return admin<WidgetSummary>(`/admin/keys/${e2eKeyId()}/widget`);
}

async function openHost(page: Page): Promise<void> {
  const q = new URLSearchParams({ key: apiKey(), endpoint: endpoint() });
  await page.goto(`/widget-host.html?${q}`);
  await page.waitForFunction(
    () => (window as unknown as { __nazrHostDone?: unknown }).__nazrHostDone != null,
    undefined,
    { timeout: 30_000 },
  );
}

test("widget report correlates with the host page's /thumbmark call", async ({ page }) => {
  const before = widgetSummary();
  const frameResponse = page.waitForResponse((r) => r.url().includes("/widget/v1/frame?"));
  const reportResponse = page.waitForResponse(
    (r) => r.url().endsWith("/widget/report") && r.request().method() === "POST",
  );
  const apiResponse = page.waitForResponse(
    (r) => r.url().endsWith("/thumbmark") && r.request().method() === "POST",
  );
  await openHost(page);

  const frame = await frameResponse;
  expect(frame.status()).toBe(200);
  expect((await frame.allHeaders())["content-security-policy"]).toMatch(/^frame-ancestors \*/);
  expect((await reportResponse).status()).toBe(200);
  const api = await apiResponse;
  expect(api.status()).toBe(200);

  const state = await page.evaluate(() => {
    const w = window as unknown as {
      __nazrWidget?: { nonce: string };
      __nazrHostDone: { nonce: string; thumbmark: string; error?: unknown };
    };
    return {
      iframe: document.querySelector("iframe") === null,
      widgetNonce: w.__nazrWidget?.nonce,
      done: w.__nazrHostDone,
    };
  });
  // The frame lives in a closed shadow root, invisible to the host document.
  expect(state.iframe).toBe(true);
  expect(state.done.error).toBeUndefined();
  expect(state.done.thumbmark).toMatch(/^[0-9a-f]{32}$/);
  expect(state.widgetNonce).toMatch(ULID);
  expect(state.done.nonce).toBe(state.widgetNonce);
  expect((api.request().postDataJSON() as { nonce?: string }).nonce).toBe(state.widgetNonce);

  let summary: WidgetSummary | undefined;
  await expect
    .poll(
      () => {
        summary = widgetSummary();
        return summary.matched;
      },
      { timeout: 10_000 },
    )
    .toBe(before.matched + 1);
  // Terminate mode observes JA4 on both connections, so nothing is unknown.
  expect(summary).toMatchObject({
    ip_mismatch: 0,
    ja4_mismatch: 0,
    ua_mismatch: 0,
    ja4_unknown: 0,
  });
});

test("widget issues a token that verifies against the JWKS and siteverify once", async ({
  page,
}) => {
  const before = widgetSummary();
  const reportResponse = page.waitForResponse(
    (r) => r.url().endsWith("/widget/report") && r.request().method() === "POST",
  );
  await openHost(page);
  await page.waitForFunction(
    () => (window as unknown as { __nazrToken?: string }).__nazrToken != null,
    undefined,
    { timeout: 30_000 },
  );

  const hostOrigin = new URL(page.url()).origin;
  const report = await reportResponse;
  expect(report.status()).toBe(200);
  const outcome = (await report.json()) as { verdict: string; token?: string };
  expect(outcome.verdict).toBe("pass");

  const state = await page.evaluate(() => {
    const w = window as unknown as {
      __nazrWidget?: { nonce?: string; token?: string };
      __nazrToken?: string;
      __nazrHostDone: { error?: unknown };
    };
    const input = document.querySelector<HTMLInputElement>("form#nazr-form input[name=nazr-token]");
    return {
      token: w.__nazrToken as string,
      widgetToken: w.__nazrWidget?.token,
      nonce: w.__nazrWidget?.nonce,
      input: input?.value,
      inputType: input?.type,
      hostError: w.__nazrHostDone.error,
    };
  });
  expect(state.hostError).toBeUndefined();
  expect(state.token).toBe(outcome.token);
  expect(state.widgetToken).toBe(state.token);
  expect(state.inputType).toBe("hidden");
  expect(state.input).toBe(state.token);

  const keyId = e2eKeyId();
  const { payload, protectedHeader } = await verifyJwt(state.token, keyId);
  expect(protectedHeader.alg).toBe("ES256");
  expect(payload.jti).toBe(state.nonce);
  expect(payload.verdict).toBe("pass");
  expect(payload.hostname).toBe(hostOrigin);

  const secret = process.env.NAZR_E2E_SECRET as string;
  const first = siteverify(secret, state.token);
  expect(first.status).toBe(200);
  expect(first.body).toMatchObject({
    success: true,
    hostname: hostOrigin,
    verdict: "pass",
    correlation: { matched: true, ip_match: true, ja4_match: true, ua_match: true },
    error_codes: [],
  });

  const second = siteverify(secret, state.token);
  expect(second.body.success).toBe(false);
  expect(second.body.error_codes).toEqual(["replayed"]);

  const wrong = siteverify(`nzs_${"a".repeat(52)}`, state.token);
  expect(wrong.status).toBe(401);
  expect(wrong.body.success).toBe(false);
  expect(wrong.body.error_codes).toEqual(["invalid-secret"]);

  const summary = widgetSummary();
  expect(summary.pass).toBe(before.pass + 1);
  expect(summary.verified).toBe(before.verified + 1);
  expect(summary.replayed).toBe(before.replayed + 1);
});

test("an inconclusive report earns a token through the interactive step", async ({
  page,
  browserName,
}) => {
  const before = widgetSummary();
  // Without Accept-Language the report scores missing_accept_language (danger 1),
  // above the e2e pass threshold of 0, so the server offers the interactive step.
  // WebKit's network stack puts the header back when a route handler removes it, so
  // there it is sent empty, which the server counts as missing too.
  await page.route("**/widget/report", (route) => {
    const headers = { ...route.request().headers() };
    if (browserName === "webkit") headers["accept-language"] = "";
    else delete headers["accept-language"];
    return route.continue({ headers });
  });
  const reportResponse = page.waitForResponse(
    (r) => r.url().endsWith("/widget/report") && r.request().method() === "POST",
  );
  const interactResponse = page.waitForResponse(
    (r) => r.url().endsWith("/widget/interact") && r.request().method() === "POST",
  );
  await openHost(page);

  const report = await reportResponse;
  expect(report.status()).toBe(200);
  const outcome = (await report.json()) as {
    verdict: string;
    token?: string;
    interactive?: { challenge: string; bits: number };
  };
  expect(outcome.verdict).toBe("inconclusive");
  expect(outcome.token).toBeUndefined();
  expect(typeof outcome.interactive?.challenge).toBe("string");

  // The iframe sits in a closed shadow root, so only page.frames() reaches it.
  const findFrame = () => page.frames().find((f) => f.url().includes("/widget/v1/frame"));
  await expect.poll(() => findFrame() !== undefined).toBe(true);
  const frame = findFrame() as NonNullable<ReturnType<typeof findFrame>>;
  await expect
    .poll(() => frame.evaluate(() => [innerWidth, innerHeight]), { timeout: 30_000 })
    .toEqual([300, 65]);

  const button = frame.locator("button");
  await expect(button).toBeVisible();
  const box = await button.boundingBox();
  if (!box) throw new Error("interactive button has no bounding box");
  // The frame records only moves over itself, so both legs stay inside its 300x65
  // viewport: enter at the top-left corner, dip to the bottom edge, then rise into
  // the button. A single straight leg would fail the straightness check.
  const inFrame = await button.evaluate((b) => b.getBoundingClientRect().toJSON());
  const left = box.x - inFrame.x;
  const top = box.y - inFrame.y;
  await page.mouse.move(left + 5, top + 5);
  await page.mouse.move(left + 40, top + 60, { steps: 10 });
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 10 });
  // A click under 300 ms after the button appears scores too_fast; pause like a reader.
  await page.waitForTimeout(400);
  await page.mouse.down();
  await page.mouse.up();

  await page.waitForFunction(
    () => (window as unknown as { __nazrToken?: string }).__nazrToken != null,
    undefined,
    { timeout: 30_000 },
  );
  const interact = await interactResponse;
  expect(interact.status()).toBe(200);
  const upgraded = (await interact.json()) as { verdict: string; token?: string };
  expect(upgraded.verdict).toBe("interactive");

  const state = await page.evaluate(() => {
    const w = window as unknown as {
      __nazrWidget?: { nonce?: string; state?: string };
      __nazrToken?: string;
    };
    const input = document.querySelector<HTMLInputElement>("form#nazr-form input[name=nazr-token]");
    return {
      token: w.__nazrToken as string,
      nonce: w.__nazrWidget?.nonce,
      widgetState: w.__nazrWidget?.state,
      input: input?.value,
    };
  });
  expect(state.token).toBe(upgraded.token);
  expect(state.input).toBe(state.token);
  expect(state.widgetState).toBe("interactive");

  const keyId = e2eKeyId();
  const { payload } = await verifyJwt(state.token, keyId);
  expect(payload.verdict).toBe("interactive");
  expect(payload.jti).toBe(state.nonce);

  const verified = siteverify(process.env.NAZR_E2E_SECRET as string, state.token);
  expect(verified.status).toBe(200);
  expect(verified.body).toMatchObject({
    success: true,
    verdict: "interactive",
    interaction: { input: "pointer", trusted: true },
  });
  expect(verified.body.interaction?.moves).toBeGreaterThanOrEqual(3);

  const summary = widgetSummary();
  expect(summary.interactive).toBe(before.interactive + 1);
});
