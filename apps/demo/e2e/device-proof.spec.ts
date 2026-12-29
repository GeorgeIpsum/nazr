import { expect, type Page, test } from "@playwright/test";
import { apiKey, endpoint } from "./helpers";
import { e2eKeyId, siteverify, verifyJwt } from "./widget-helpers";

const FP = /^[0-9a-f]{32}$/;
const ULID = /^[0-9A-HJKMNP-TV-Z]{26}$/;

interface ProofOptions {
  bind?: string;
  fallback?: boolean;
  timeoutMs?: number;
}

interface Proof {
  fingerprint: string;
  visitorId?: string;
  token?: string;
  source: string;
}

// A token needs a "pass", so navigator.webdriver is hidden as in widget.spec.ts.
// device-proof-webdriver.spec.ts covers the browser that does not hide it.
test.use({ launchOptions: { args: ["--disable-blink-features=AutomationControlled"] } });

test.beforeEach(async ({ page }) => {
  const q = new URLSearchParams({ key: apiKey(), endpoint: endpoint() });
  await page.goto(`/device-proof.html?${q}`);
});

function getProof(page: Page, options: ProofOptions): Promise<Proof | null> {
  return page.evaluate(
    (o) =>
      (
        window as unknown as { __nazrGetProof: (o: ProofOptions) => Promise<Proof | null> }
      ).__nazrGetProof(o),
    options,
  );
}

/** Asks for a proof that must carry a token, and returns it with the token's verified claims. */
async function getVerified(page: Page, bind: string) {
  const proof = await getProof(page, { bind });
  expect(proof?.token).toBeTruthy();
  const { fingerprint, visitorId, source, token } = proof as Proof & { token: string };
  const { payload } = await verifyJwt(token, e2eKeyId());
  return { fingerprint, visitorId, source, token, payload };
}

test("returns a token that names the device", async ({ page }) => {
  const proof = await getVerified(page, "e2e-bind-1");
  expect(proof.source).toBe("frame");
  expect(proof.fingerprint).toMatch(FP);
  expect(proof.visitorId).toMatch(ULID);

  expect(proof.payload.fp).toBe(proof.fingerprint);
  expect(proof.payload.vid).toBe(proof.visitorId);
  expect(proof.payload.bind).toBe("e2e-bind-1");
  expect(["new", "fp", "ticket"]).toContain(proof.payload.vsrc);
  expect(proof.payload.verdict).toBe("pass");
});

test("a second call refreshes the token", async ({ page }) => {
  const first = await getVerified(page, "e2e-bind-1");
  const second = await getVerified(page, "e2e-bind-2");

  expect(second.payload.jti).toMatch(ULID);
  expect(second.payload.jti).not.toBe(first.payload.jti);
  expect(second.payload.fp).toBe(first.payload.fp);
  expect(second.payload.vid).toBe(first.payload.vid);
  expect(second.payload.bind).toBe("e2e-bind-2");
  // This suite runs only Chromium, where the frame can store its ticket. Another
  // browser project may need to accept "fp" too.
  expect(second.payload.vsrc).toBe("ticket");
});

test("siteverify returns the same identifiers", async ({ page }) => {
  const { token, payload } = await getVerified(page, "e2e-bind-1");
  expect(payload.fp).toMatch(FP);
  expect(payload.vid).toMatch(ULID);

  const { status, body } = siteverify(process.env.NAZR_E2E_SECRET as string, token);
  expect(status).toBe(200);
  expect(body).toMatchObject({
    success: true,
    fingerprint: payload.fp,
    visitor_id: payload.vid,
    bind: payload.bind,
  });
});

test("a blocked frame uses the fallback", async ({ page }) => {
  let blocked = 0;
  await page.route("**/widget/v1/frame?*", (r) => {
    blocked++;
    return r.abort();
  });

  // toEqual ignores undefined properties, so the absent token is checked by key.
  const proof = await getProof(page, { timeoutMs: 1000, fallback: true });
  expect(proof).toEqual({
    fingerprint: "fallback-fp",
    visitorId: "fallback-vid",
    source: "fallback",
  });
  expect(proof).not.toHaveProperty("token");

  expect(await getProof(page, { timeoutMs: 1000 })).toBeNull();
  expect(blocked).toBe(2);
});

test("an invalid bind is refused by the server", async ({ page }) => {
  const url = `${endpoint()}/widget/v1/frame?k=${encodeURIComponent(apiKey())}&b=a%20b`;
  const response = page.waitForResponse(url);
  // The frame route sends no CORS headers, so the page cannot read the status itself.
  await page.evaluate((u) => fetch(u, { mode: "no-cors" }).then(() => undefined), url);
  expect((await response).status()).toBe(400);
});
