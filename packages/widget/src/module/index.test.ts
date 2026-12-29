import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { type DeviceProofOptions, getDeviceProof } from "./index";

const ORIGIN = "https://nazr.example";
const FP = "0123456789abcdef0123456789abcdef";
const VID = "01ARZ3NDEKTSV4RRFFQ69G5FAV";
const FALLBACK = { fingerprint: "f", visitorId: "v", source: "fallback" };

let iframes: HTMLIFrameElement[];
let added: number;
let removed: number;

beforeEach(() => {
  vi.useFakeTimers();
  iframes = [];
  added = 0;
  removed = 0;
  const create = document.createElement.bind(document);
  vi.spyOn(document, "createElement").mockImplementation(((
    tag: string,
    options?: ElementCreationOptions,
  ) => {
    const el = create(tag, options);
    if (el instanceof HTMLIFrameElement) {
      // jsdom gives an iframe in a shadow root no contentWindow, so lend it one of its own.
      const lender = create("iframe");
      document.documentElement.appendChild(lender);
      Object.defineProperty(el, "contentWindow", {
        value: lender.contentWindow,
        configurable: true,
      });
      lender.remove();
      iframes.push(el);
    }
    return el;
  }) as typeof document.createElement);
  const add = window.addEventListener.bind(window);
  vi.spyOn(window, "addEventListener").mockImplementation(((type: string, fn: EventListener) => {
    if (type === "message") added++;
    add(type, fn);
  }) as typeof window.addEventListener);
  const remove = window.removeEventListener.bind(window);
  vi.spyOn(window, "removeEventListener").mockImplementation(((type: string, fn: EventListener) => {
    if (type === "message") removed++;
    remove(type, fn);
  }) as typeof window.removeEventListener);
});

afterEach(() => {
  const timers = vi.getTimerCount();
  vi.restoreAllMocks();
  vi.useRealTimers();
  // Every call has settled by now, so it must have left nothing behind.
  expect(removed).toBe(added);
  expect(timers).toBe(0);
  for (const iframe of iframes) expect(hostOf(iframe).isConnected).toBe(false);
});

function options(extra: Partial<DeviceProofOptions> = {}): DeviceProofOptions {
  return { endpoint: ORIGIN, apiKey: "nzr_x", ...extra };
}

function fallback() {
  return vi.fn(async () => ({ fingerprint: "f", visitorId: "v" }));
}

function hostOf(iframe: HTMLIFrameElement): Element {
  return (iframe.getRootNode() as ShadowRoot).host;
}

function send(
  iframe: HTMLIFrameElement,
  data: unknown,
  opts: { origin?: string; source?: MessageEventSource | null } = {},
) {
  window.dispatchEvent(
    new MessageEvent("message", {
      data,
      origin: opts.origin ?? ORIGIN,
      source: opts.source === undefined ? iframe.contentWindow : opts.source,
    }),
  );
}

/** Records whether the promise has settled, without waiting for it. */
function watch(promise: Promise<unknown>) {
  const state = { settled: false };
  promise.finally(() => {
    state.settled = true;
  });
  return state;
}

const flush = () => vi.advanceTimersByTimeAsync(0);

describe("getDeviceProof", () => {
  it("mounts a hidden frame with k and b", async () => {
    const bound = getDeviceProof(options({ bind: "abc" }));
    const plain = getDeviceProof(options());
    expect(iframes.map((f) => f.src)).toEqual([
      `${ORIGIN}/widget/v1/frame?k=nzr_x&b=abc`,
      `${ORIGIN}/widget/v1/frame?k=nzr_x`,
    ]);
    const [iframe] = iframes;
    expect(iframe.width).toBe("0");
    expect(iframe.height).toBe("0");
    expect(iframe.getAttribute("aria-hidden")).toBe("true");
    expect(hostOf(iframe).parentNode).toBe(document.body);
    expect(hostOf(iframe).shadowRoot).toBeNull();
    expect(window.__nazrWidget).toBeUndefined();
    for (const f of iframes) send(f, { type: "nazr:error", reason: "invalid" });
    await Promise.all([bound, plain]);
  });

  it("resolves a token", async () => {
    const spy = fallback();
    const proof = getDeviceProof(options({ fallback: spy }));
    const host = hostOf(iframes[0]);
    expect(host.isConnected).toBe(true);
    send(iframes[0], { type: "nazr:token", token: "t", fingerprint: FP, visitorId: VID });
    expect(host.isConnected).toBe(false);
    expect(await proof).toEqual({
      fingerprint: FP,
      visitorId: VID,
      token: "t",
      source: "frame",
    });
    expect(spy).not.toHaveBeenCalled();
  });

  it("leaves out a missing or malformed visitorId", async () => {
    for (const visitorId of [undefined, 5, "nope"]) {
      const proof = getDeviceProof(options());
      const iframe = iframes[iframes.length - 1];
      send(iframe, { type: "nazr:token", token: "t", fingerprint: FP, visitorId });
      expect(await proof).toStrictEqual({ fingerprint: FP, token: "t", source: "frame" });
    }
  });

  it.each(["inconclusive", "pow_failed", "network"])(
    "resolves an unverified fingerprint (%s)",
    async (reason) => {
      const spy = fallback();
      const proof = getDeviceProof(options({ fallback: spy }));
      send(iframes[0], { type: "nazr:error", reason, fingerprint: FP });
      expect(await proof).toStrictEqual({ fingerprint: FP, source: "frame" });
      expect(spy).not.toHaveBeenCalled();
    },
  );

  it.each([
    ["an error without a fingerprint", { type: "nazr:error", reason: "invalid" }],
    ["an error with a malformed one", { type: "nazr:error", reason: "network", fingerprint: "x" }],
    ["a token without a fingerprint", { type: "nazr:token", token: "t" }],
    ["a token with a malformed one", { type: "nazr:token", token: "t", fingerprint: 5 }],
    ["a token message without a token", { type: "nazr:token", fingerprint: FP }],
  ])("falls back on %s", async (_name, message) => {
    const proof = getDeviceProof(options({ fallback: fallback() }));
    send(iframes[0], message);
    expect(await proof).toEqual(FALLBACK);

    const none = getDeviceProof(options());
    send(iframes[1], message);
    expect(await none).toBeNull();
  });

  it("keeps the fallback's visitorId only when it is a string", async () => {
    const odd = vi.fn(async () => ({ fingerprint: "f", visitorId: 5 }));
    const proof = getDeviceProof(options({ fallback: odd as never }));
    send(iframes[0], { type: "nazr:error", reason: "invalid" });
    expect(await proof).toStrictEqual({ fingerprint: "f", source: "fallback" });
  });

  it("falls back on timeout", async () => {
    const spy = fallback();
    const proof = getDeviceProof(options({ timeoutMs: 2000, fallback: spy }));
    const host = hostOf(iframes[0]);
    await vi.advanceTimersByTimeAsync(1999);
    expect(spy).not.toHaveBeenCalled();
    expect(host.isConnected).toBe(true);
    await vi.advanceTimersByTimeAsync(1);
    expect(await proof).toEqual(FALLBACK);
    expect(host.isConnected).toBe(false);
  });

  it("ignores other senders", async () => {
    const proof = getDeviceProof(options());
    const state = watch(proof);
    const [iframe] = iframes;
    const token = { type: "nazr:token", token: "t", fingerprint: FP };
    send(iframe, token, { source: window });
    send(iframe, token, { source: null });
    send(iframe, token, { origin: "https://evil.example" });
    send(iframe, { type: "nazr:challenge", id: "c" });
    send(iframe, { type: "nazr:interactive" });
    send(iframe, null);
    send(iframe, "nazr:token");
    await flush();
    expect(state.settled).toBe(false);
    send(iframe, token);
    expect(await proof).toMatchObject({ token: "t" });
  });

  it("does not match a null source to a detached frame", async () => {
    const proof = getDeviceProof(options({ timeoutMs: 1000 }));
    Object.defineProperty(iframes[0], "contentWindow", { value: null });
    send(iframes[0], { type: "nazr:token", token: "t", fingerprint: FP });
    await vi.advanceTimersByTimeAsync(1000);
    expect(await proof).toBeNull();
  });

  it.each([
    ["an endpoint that is not a URL", { endpoint: "not a url" }],
    ["an endpoint that is not http(s)", { endpoint: "ftp://x" }],
    ["an empty apiKey", { apiKey: "" }],
  ])("never rejects: %s", async (_name, extra) => {
    expect(await getDeviceProof(options(extra))).toBeNull();
    expect(iframes).toHaveLength(0);
  });

  it("never rejects: undefined options", async () => {
    expect(await getDeviceProof(undefined as never)).toBeNull();
  });

  it("never rejects: no document", async () => {
    vi.stubGlobal("document", undefined);
    try {
      expect(await getDeviceProof(options())).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it.each([
    [
      "throws",
      () => {
        throw new Error("no");
      },
    ],
    ["rejects", () => Promise.reject(new Error("no"))],
    ["returns {}", async () => ({})],
    ["returns a numeric fingerprint", async () => ({ fingerprint: 5 })],
    ["returns an empty fingerprint", async () => ({ fingerprint: "" })],
    ["returns null", async () => null],
  ])("never rejects: a fallback that %s", async (_name, fn) => {
    const proof = getDeviceProof(options({ fallback: fn as never }));
    send(iframes[0], { type: "nazr:error", reason: "invalid" });
    expect(await proof).toBeNull();
  });

  it.each(["a b", "", "x".repeat(129), 5])("bad bind skips the frame (%j)", async (bind) => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const proof = getDeviceProof(options({ bind: bind as string, fallback: fallback() }));
    expect(await proof).toEqual(FALLBACK);
    expect(error).toHaveBeenCalledTimes(1);
    expect(iframes).toHaveLength(0);
  });

  it.each([
    [5, 1000],
    [1e9, 60_000],
    [undefined, 10_000],
    [Number.NaN, 10_000],
  ])("bounds its time: timeoutMs %s behaves as %i", async (timeoutMs, expected) => {
    const proof = getDeviceProof(options({ timeoutMs }));
    const state = watch(proof);
    await vi.advanceTimersByTimeAsync(expected - 1);
    expect(state.settled).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(state.settled).toBe(true);
    expect(await proof).toBeNull();
  });

  it.each([
    [undefined, 5000],
    [200, 200],
    [1e9, 30_000],
  ])("bounds its time: fallbackTimeoutMs %s behaves as %i", async (fallbackTimeoutMs, expected) => {
    const never = () => new Promise<never>(() => {});
    const proof = getDeviceProof(options({ fallback: never, fallbackTimeoutMs }));
    const state = watch(proof);
    send(iframes[0], { type: "nazr:error", reason: "invalid" });
    await vi.advanceTimersByTimeAsync(expected - 1);
    expect(state.settled).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(state.settled).toBe(true);
    expect(await proof).toBeNull();
  });

  it("bounds its time: fallbackTimeoutMs 0 never calls the fallback", async () => {
    const spy = fallback();
    const proof = getDeviceProof(options({ fallback: spy, fallbackTimeoutMs: 0 }));
    send(iframes[0], { type: "nazr:error", reason: "invalid" });
    expect(await proof).toBeNull();
    expect(spy).not.toHaveBeenCalled();
  });

  it("two calls at once", async () => {
    const first = getDeviceProof(options());
    const second = getDeviceProof(options());
    const state = watch(first);
    expect(iframes).toHaveLength(2);
    send(iframes[1], { type: "nazr:token", token: "t2", fingerprint: FP });
    expect(await second).toMatchObject({ token: "t2" });
    await flush();
    expect(state.settled).toBe(false);
    expect(hostOf(iframes[0]).isConnected).toBe(true);
    send(iframes[0], { type: "nazr:token", token: "t1", fingerprint: FP });
    expect(await first).toMatchObject({ token: "t1" });
  });

  it("works before body exists", async () => {
    const body = document.body;
    body.remove();
    try {
      const proof = getDeviceProof(options());
      expect(hostOf(iframes[0]).parentNode).toBe(document.documentElement);
      send(iframes[0], { type: "nazr:token", token: "t", fingerprint: FP });
      expect(await proof).toMatchObject({ token: "t" });
    } finally {
      document.documentElement.appendChild(body);
    }
  });

  it("imports nothing outside the module", () => {
    const source = readFileSync(join(import.meta.dirname, "index.ts"), "utf8");
    const paths = [
      ...source.matchAll(/^\s*(?:import|export)\b[^;"']*\bfrom\s*["']([^"']+)["']/gm),
      ...source.matchAll(/^\s*import\s*["']([^"']+)["']/gm),
      ...source.matchAll(/\bimport\s*\(\s*["'`]([^"'`]+)["'`]/g),
    ].map((m) => m[1]);
    // src/module/ has no subdirectories, so only "./name" stays inside it.
    expect(paths.filter((p) => !/^\.\/[^/]+$/.test(p))).toEqual([]);
  });
});
