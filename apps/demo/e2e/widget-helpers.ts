import { execFileSync } from "node:child_process";
import { test as base, expect } from "@playwright/test";
import { createLocalJWKSet, type JSONWebKeySet, jwtVerify } from "jose";
import { apiKey, endpoint } from "./helpers";

interface Siteverify {
  success: boolean;
  hostname?: string;
  verdict?: string;
  correlation?: { matched: boolean; ip_match: boolean; ja4_match: boolean; ua_match: boolean };
  interaction?: {
    input: string;
    pointer_type: string;
    trusted: boolean;
    moves: number;
    path_px: number;
    straightness: number;
    elapsed_ms: number;
    signals: Record<string, boolean>;
  };
  error_codes: string[];
}

/**
 * `test` for the specs that need a "pass" verdict, and so a token. Every Playwright
 * browser sets navigator.webdriver, which classifies as a bot and yields
 * "inconclusive". Chromium has a launch flag that leaves the property unset. Firefox
 * and WebKit have none, so there the getter is replaced before any page script runs,
 * in every frame (the widget frame included).
 */
export const test = base.extend({
  launchOptions: [
    async ({ browserName, launchOptions }, use) => {
      await use(
        browserName === "chromium"
          ? {
              ...launchOptions,
              args: [
                ...(launchOptions.args ?? []),
                "--disable-blink-features=AutomationControlled",
              ],
            }
          : launchOptions,
      );
    },
    { scope: "worker" },
  ],
  context: async ({ browserName, context }, use) => {
    if (browserName !== "chromium") {
      await context.addInitScript(() => {
        Object.defineProperty(Navigator.prototype, "webdriver", {
          get: () => false,
          configurable: true,
        });
      });
    }
    await use(context);
  },
});

export function admin<T>(path: string): T {
  // Ignore the self-signed certificate, as global-setup's readiness probe does.
  const out = execFileSync(
    "curl",
    [
      "-ksS",
      "--fail",
      "-H",
      `Authorization: Bearer ${process.env.NAZR_E2E_ADMIN_TOKEN}`,
      `${endpoint()}${path}`,
    ],
    { stdio: ["ignore", "pipe", "pipe"] },
  ).toString();
  return JSON.parse(out) as T;
}

export function e2eKeyId(): string {
  // Match the prefix too: a reused NAZR_E2E_DATABASE_URL holds older "e2e" keys.
  const keys = admin<{ id: string; label: string; prefix: string }[]>("/admin/keys");
  const key = keys.find((k) => k.label === "e2e" && apiKey().startsWith(`nzr_${k.prefix}`));
  expect(key).toBeDefined();
  return key?.id as string;
}

/** POSTs to siteverify without --fail so error statuses still yield their body. */
export function siteverify(secret: string, token: string): { status: number; body: Siteverify } {
  const out = execFileSync(
    "curl",
    [
      "-ksS",
      "-H",
      "content-type: application/json",
      "-d",
      JSON.stringify({ secret, token }),
      "-w",
      "\n%{http_code}",
      `${endpoint()}/widget/v1/siteverify`,
    ],
    { stdio: ["ignore", "pipe", "pipe"] },
  ).toString();
  const nl = out.lastIndexOf("\n");
  return { status: Number(out.slice(nl + 1)), body: JSON.parse(out.slice(0, nl)) as Siteverify };
}

/** Verifies a widget token against the served JWKS for the given key. */
export async function verifyJwt(token: string, keyId: string) {
  const jwks = JSON.parse(
    execFileSync("curl", ["-ksS", "--fail", `${endpoint()}/widget/v1/jwks.json`], {
      stdio: ["ignore", "pipe", "pipe"],
    }).toString(),
  ) as JSONWebKeySet;
  return jwtVerify(token, createLocalJWKSet(jwks), {
    issuer: endpoint(),
    audience: keyId,
    algorithms: ["ES256"],
  });
}
