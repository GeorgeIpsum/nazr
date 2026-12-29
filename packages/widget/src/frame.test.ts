import { afterEach, describe, expect, it, vi } from "vitest";
import { type FrameMessage, reportFromFrame } from "./frame";

type Deps = Parameters<typeof reportFromFrame>[0];

const ID = "01HXABCDEFGHJKMNPQRSTVWXYZ";

function b64url(s: string): string {
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

const CHALLENGE = `${b64url(
  JSON.stringify({ id: ID, exp: 1893456000, bits: 8, kid: "k", origin: "https://shop.example" }),
)}.mac`;

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

interface Opts {
  search?: string;
  challenge?: string | null;
  fetchImpl?: () => Promise<Response>;
  solveImpl?: (id: string, bits: number, signal?: AbortSignal) => Promise<string>;
  storage?: Deps["storage"];
  /** The data-ticket value; the attribute is absent when undefined. */
  ticket?: string;
}

function makeDeps(o: Opts = {}) {
  const script = document.createElement("script");
  const challenge = o.challenge === undefined ? CHALLENGE : o.challenge;
  if (challenge !== null) script.dataset.challenge = challenge;
  script.dataset.powBits = "8";
  script.dataset.origin = "https://shop.example";
  script.dataset.worker = "/widget/v1/worker.x.js";
  if (o.ticket !== undefined) script.dataset.ticket = o.ticket;
  const getThumbmark = vi.fn(async () => ({ thumbmark: "deadbeef", components: { a: 1 } }));
  const fetch = vi.fn(o.fetchImpl ?? (async () => json({ verdict: "pass", token: "t.o.k" })));
  const solve = vi.fn(o.solveImpl ?? (async () => "42"));
  const messages: FrameMessage[] = [];
  const deps: Deps = {
    script,
    location: { search: o.search ?? "?k=nzr_x" } as Location,
    fetch: fetch as unknown as typeof globalThis.fetch,
    getThumbmark: getThumbmark as unknown as Deps["getThumbmark"],
    solve,
    post: (m) => messages.push(m),
    doc: document,
    now: () => performance.now(),
    storage: o.storage ?? null,
  };
  return { deps, fetch, getThumbmark, solve, messages };
}

describe("reportFromFrame", () => {
  it("posts the challenge, reports, then posts the token", async () => {
    const { deps, fetch, solve, getThumbmark, messages } = makeDeps();
    await reportFromFrame(deps);
    expect(messages).toEqual([
      { type: "nazr:challenge", id: ID },
      { type: "nazr:token", token: "t.o.k" },
    ]);
    expect(solve).toHaveBeenCalledWith(ID, 8);
    expect((getThumbmark.mock.calls[0] as unknown[])[0]).toEqual({
      collect_beacon: false,
      cache_api_call: false,
    });
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/widget/report");
    expect(init.method).toBe("POST");
    expect(init.headers).toEqual({ "x-api-key": "nzr_x", "Content-Type": "application/json" });
    expect(JSON.parse(init.body as string)).toEqual({
      challenge: CHALLENGE,
      pow: "42",
      components: { a: 1 },
      clientHash: "deadbeef",
    });
  });

  it.each(["inconclusive", "pow_failed", "invalid"])("relays verdict %s", async (verdict) => {
    const { deps, messages } = makeDeps({ fetchImpl: async () => json({ verdict }) });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason: verdict });
  });

  it("maps an unknown verdict to network", async () => {
    const { deps, messages } = makeDeps({ fetchImpl: async () => json({ verdict: "weird" }) });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason: "network" });
  });

  it("reports network when fetch rejects", async () => {
    const { deps, messages } = makeDeps({ fetchImpl: () => Promise.reject(new TypeError("x")) });
    await expect(reportFromFrame(deps)).resolves.toBeUndefined();
    expect(messages[1]).toEqual({ type: "nazr:error", reason: "network" });
  });

  it("reports network on a 500", async () => {
    const { deps, messages } = makeDeps({ fetchImpl: async () => json({}, 500) });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason: "network" });
  });

  it("reports network on unparsable JSON", async () => {
    const { deps, messages } = makeDeps({ fetchImpl: async () => new Response("nope") });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason: "network" });
  });

  it("reports network when the worker fails", async () => {
    const { deps, fetch, messages } = makeDeps({ solveImpl: () => Promise.reject(new Error("w")) });
    await expect(reportFromFrame(deps)).resolves.toBeUndefined();
    expect(fetch).not.toHaveBeenCalled();
    expect(messages).toEqual([
      { type: "nazr:challenge", id: ID },
      { type: "nazr:error", reason: "network" },
    ]);
  });

  it("reports invalid without fetching for a malformed challenge", async () => {
    const { deps, fetch, messages } = makeDeps({ challenge: "!!!.mac" });
    await reportFromFrame(deps);
    expect(fetch).not.toHaveBeenCalled();
    expect(messages).toEqual([{ type: "nazr:error", reason: "invalid" }]);
  });

  it("stays silent when k is missing", async () => {
    const { deps, fetch, messages } = makeDeps({ search: "?n=abc" });
    await reportFromFrame(deps);
    expect(fetch).not.toHaveBeenCalled();
    expect(messages).toEqual([]);
  });

  it("stays silent when data-challenge is missing or empty", async () => {
    for (const challenge of [null, ""]) {
      const { deps, fetch, messages } = makeDeps({ challenge });
      await reportFromFrame(deps);
      expect(fetch).not.toHaveBeenCalled();
      expect(messages).toEqual([]);
    }
  });
});

const FP = "0123456789abcdef0123456789abcdef";
const VID = "01HXABCDEFGHJKMNPQRSTVWXYZ";
const TICKET_KEY = "nazr:vt:nzr_x";

function makeStorage(initial: Record<string, string> = {}) {
  const items = new Map(Object.entries(initial));
  return {
    items,
    getItem: vi.fn((k: string) => items.get(k) ?? null),
    setItem: vi.fn((k: string, v: string) => {
      items.set(k, v);
    }),
  };
}

function throwingStorage() {
  const fail = () => {
    throw new DOMException("denied", "SecurityError");
  };
  return { getItem: vi.fn(fail), setItem: vi.fn(fail) };
}

function sentBody(fetch: ReturnType<typeof makeDeps>["fetch"], call = 0) {
  const [, init] = fetch.mock.calls[call] as unknown as [string, RequestInit];
  return JSON.parse(init.body as string);
}

describe("reportFromFrame device identifiers", () => {
  it("relays fingerprint and visitorId with the token", async () => {
    const { deps, messages } = makeDeps({
      fetchImpl: async () =>
        json({ verdict: "pass", token: "t.o.k", fingerprint: FP, visitor_id: VID }),
    });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({
      type: "nazr:token",
      token: "t.o.k",
      fingerprint: FP,
      visitorId: VID,
    });
  });

  it.each([
    ["inconclusive", "inconclusive"],
    ["pow_failed", "pow_failed"],
    ["pass", "network"], // a pass without a token
  ])("relays fingerprint with an error: verdict %s", async (verdict, reason) => {
    const { deps, messages } = makeDeps({
      fetchImpl: async () => json({ verdict, fingerprint: FP }),
    });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason, fingerprint: FP });
  });

  it.each(["XYZ", 7, FP.toUpperCase(), `${FP}0`])(
    "drops malformed identifiers: fingerprint %s",
    async (fingerprint) => {
      const { deps, messages } = makeDeps({
        fetchImpl: async () =>
          json({ verdict: "pass", token: "t.o.k", fingerprint, visitor_id: "abc" }),
      });
      await reportFromFrame(deps);
      expect(messages[1]).toStrictEqual({ type: "nazr:token", token: "t.o.k" });
    },
  );
});

describe("reportFromFrame continuity ticket", () => {
  it("sends the stored ticket", async () => {
    const { deps, fetch } = makeDeps({
      ticket: "1",
      storage: makeStorage({ [TICKET_KEY]: "tick" }),
    });
    await reportFromFrame(deps);
    expect(sentBody(fetch).ticket).toBe("tick");
  });

  it("sends no ticket key when nothing is stored for this key", async () => {
    const { deps, fetch } = makeDeps({
      ticket: "1",
      storage: makeStorage({ "nazr:vt:nzr_other": "tick" }),
    });
    await reportFromFrame(deps);
    expect(sentBody(fetch)).not.toHaveProperty("ticket");
  });

  it("stores the answer's ticket and keeps it from the parent", async () => {
    const storage = makeStorage({ [TICKET_KEY]: "old" });
    const { deps, messages } = makeDeps({
      ticket: "1",
      storage,
      fetchImpl: async () => json({ verdict: "pass", token: "t.o.k", ticket: "new" }),
    });
    await reportFromFrame(deps);
    expect(storage.setItem.mock.calls).toEqual([[TICKET_KEY, "new"]]);
    expect(messages).toStrictEqual([
      { type: "nazr:challenge", id: ID },
      { type: "nazr:token", token: "t.o.k" },
    ]);
  });

  it("does not store a ticket that is not a string", async () => {
    const storage = makeStorage();
    const { deps } = makeDeps({
      ticket: "1",
      storage,
      fetchImpl: async () => json({ verdict: "pass", token: "t.o.k", ticket: 7 }),
    });
    await reportFromFrame(deps);
    expect(storage.setItem).not.toHaveBeenCalled();
  });

  it("does not touch storage when the switch is off", async () => {
    const storage = makeStorage({ [TICKET_KEY]: "tick" });
    const { deps, fetch } = makeDeps({
      ticket: "",
      storage,
      fetchImpl: async () => json({ verdict: "pass", token: "t.o.k", ticket: "new" }),
    });
    await reportFromFrame(deps);
    expect(storage.getItem).not.toHaveBeenCalled();
    expect(storage.setItem).not.toHaveBeenCalled();
    expect(sentBody(fetch)).not.toHaveProperty("ticket");
  });

  it.each([
    ["throwing storage", throwingStorage],
    ["no storage", () => null],
  ])("survives %s", async (_name, make) => {
    const storage = make();
    const { deps, fetch, messages } = makeDeps({
      ticket: "1",
      storage,
      fetchImpl: async () => json({ verdict: "pass", token: "t.o.k", ticket: "new" }),
    });
    await reportFromFrame(deps);
    if (storage) {
      expect(storage.getItem).toHaveBeenCalled();
      expect(storage.setItem).toHaveBeenCalled();
    }
    expect(sentBody(fetch)).toEqual({
      challenge: CHALLENGE,
      pow: "42",
      components: { a: 1 },
      clientHash: "deadbeef",
    });
    expect(messages).toEqual([
      { type: "nazr:challenge", id: ID },
      { type: "nazr:token", token: "t.o.k" },
    ]);
  });
});

const STAGED = "c3RhZ2Vk.mac";
const OFFER = { verdict: "inconclusive", interactive: { challenge: STAGED, bits: 12 } };

/** Answers each fetch with the next body in turn. */
function sequence(...bodies: unknown[]): () => Promise<Response> {
  let i = 0;
  return async () => json(bodies[Math.min(i++, bodies.length - 1)]);
}

async function button(): Promise<HTMLButtonElement> {
  return vi.waitFor(() => {
    const b = document.querySelector("button");
    if (!b) throw new Error("no button yet");
    return b;
  });
}

function press(b: HTMLButtonElement): void {
  b.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
}

describe("reportFromFrame interactive step", () => {
  afterEach(() => {
    document.body.innerHTML = "";
  });

  it("renders, records, solves the harder challenge and relays the token", async () => {
    const { deps, fetch, solve, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence(OFFER, { verdict: "interactive", token: "t.o.k" }),
      solveImpl: async (_id, bits) => (bits === 12 ? "4242" : "42"),
    });
    const done = reportFromFrame(deps);
    const b = await button();
    expect(b.textContent).toBe("Verify you are human");
    press(b);
    await done;
    expect(messages).toEqual([
      { type: "nazr:challenge", id: ID },
      { type: "nazr:interactive" },
      { type: "nazr:token", token: "t.o.k" },
    ]);
    expect(solve.mock.calls).toEqual([
      [ID, 8],
      [ID, 12, expect.any(AbortSignal)],
    ]);
    expect((solve.mock.calls[1] as unknown[])[2]).toHaveProperty("aborted", false);
    expect(fetch).toHaveBeenCalledTimes(2);
    const [url, init] = fetch.mock.calls[1] as unknown as [string, RequestInit];
    expect(url).toBe("/widget/interact");
    expect(init.method).toBe("POST");
    expect(init.headers).toEqual({ "x-api-key": "nzr_x", "Content-Type": "application/json" });
    const body = JSON.parse(init.body as string);
    expect(Object.keys(body).sort()).toEqual(["challenge", "pow", "trace"]);
    expect(body.challenge).toBe(STAGED);
    expect(body.pow).toBe("4242");
    expect(body.trace.input).toBe("keyboard");
    expect(Object.keys(body.trace).sort()).toEqual([
      "click_ms",
      "input",
      "moves",
      "path_px",
      "pointer_type",
      "shown_ms",
      "straightness",
      "trusted",
      "visible",
    ]);
    expect(b.textContent).toContain("Verified");
  });

  it("waits for the solution when the click comes first", async () => {
    let resolveSecond: (c: string) => void = () => {};
    const { deps, fetch, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence(OFFER, { verdict: "interactive", token: "t.o.k" }),
      solveImpl: (_id, bits) =>
        bits === 12
          ? new Promise<string>((r) => {
              resolveSecond = r;
            })
          : Promise.resolve("42"),
    });
    const done = reportFromFrame(deps);
    const b = await button();
    press(b);
    for (let i = 0; i < 10; i++) await new Promise((r) => setTimeout(r, 0));
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(b.textContent).toBe("Verifying…");
    expect(b.disabled).toBe(true);
    resolveSecond("777");
    await done;
    expect(fetch).toHaveBeenCalledTimes(2);
    const [, init] = fetch.mock.calls[1] as unknown as [string, RequestInit];
    expect(JSON.parse(init.body as string).pow).toBe("777");
    expect(messages[2]).toEqual({ type: "nazr:token", token: "t.o.k" });
  });

  it.each(["interactive_failed", "invalid"])("relays interact verdict %s", async (verdict) => {
    const { deps, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence(OFFER, { verdict }),
    });
    const done = reportFromFrame(deps);
    const b = await button();
    press(b);
    await done;
    expect(messages[2]).toEqual({ type: "nazr:error", reason: verdict });
    expect(b.textContent).toBe("Verification failed");
  });

  it.each([
    ["an unknown verdict", () => sequence(OFFER, { verdict: "pass", token: "t" })],
    ["interactive without a token", () => sequence(OFFER, { verdict: "interactive" })],
    [
      "a 500",
      () => {
        let i = 0;
        return async () => (i++ === 0 ? json(OFFER) : json({}, 500));
      },
    ],
    [
      "a rejected fetch",
      () => {
        let i = 0;
        return async () => {
          if (i++ === 0) return json(OFFER);
          throw new TypeError("x");
        };
      },
    ],
  ])("maps %s to network", async (_name, make) => {
    const { deps, messages } = makeDeps({ search: "?k=nzr_x&i=1", fetchImpl: make() });
    const done = reportFromFrame(deps);
    const b = await button();
    press(b);
    await expect(done).resolves.toBeUndefined();
    expect(messages[2]).toEqual({ type: "nazr:error", reason: "network" });
    expect(b.textContent).toBe("Verification failed");
  });

  it("maps a failed interactive proof-of-work to network without posting", async () => {
    const { deps, fetch, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence(OFFER),
      solveImpl: (_id, bits) =>
        bits === 12 ? Promise.reject(new Error("w")) : Promise.resolve("42"),
    });
    const done = reportFromFrame(deps);
    press(await button());
    await done;
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(messages[2]).toEqual({ type: "nazr:error", reason: "network" });
  });

  it.each([
    ["the interact answer's", { fingerprint: "f".repeat(32) }, "f".repeat(32)],
    ["else the report answer's", {}, FP],
  ])("carries the ticket and %s fingerprint", async (_name, extra, fingerprint) => {
    const storage = makeStorage({ [TICKET_KEY]: "tick" });
    const { deps, fetch, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      ticket: "1",
      storage,
      fetchImpl: sequence(
        { ...OFFER, fingerprint: FP },
        { verdict: "interactive", token: "t.o.k", visitor_id: VID, ticket: "new", ...extra },
      ),
    });
    const done = reportFromFrame(deps);
    press(await button());
    await done;
    expect(sentBody(fetch, 1).ticket).toBe("tick");
    expect(storage.items.get(TICKET_KEY)).toBe("new");
    expect(messages[2]).toStrictEqual({
      type: "nazr:token",
      token: "t.o.k",
      fingerprint,
      visitorId: VID,
    });
  });

  it("carries the fingerprint with interactive_failed", async () => {
    const { deps, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence({ ...OFFER, fingerprint: FP }, { verdict: "interactive_failed" }),
    });
    const done = reportFromFrame(deps);
    press(await button());
    await done;
    expect(messages[2]).toEqual({
      type: "nazr:error",
      reason: "interactive_failed",
      fingerprint: FP,
    });
  });

  it("carries no fingerprint with an invalid interact verdict", async () => {
    const { deps, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence({ ...OFFER, fingerprint: FP }, { verdict: "invalid" }),
    });
    const done = reportFromFrame(deps);
    press(await button());
    await done;
    expect(messages[2]).toStrictEqual({ type: "nazr:error", reason: "invalid" });
  });

  it("fails with invalid once the offer's ttl_ms passes before the click", async () => {
    // The frame's clock is far from the challenge's exp: only ttl_ms counts.
    vi.useFakeTimers({ now: 5_000_000_000_000 });
    try {
      const staged = `${b64url(JSON.stringify({ id: ID, exp: 1_000_000_060, bits: 12 }))}.mac`;
      // The interactive solve never finishes on its own: only the abort ends its worker.
      const { deps, fetch, solve, messages } = makeDeps({
        search: "?k=nzr_x&i=1",
        fetchImpl: sequence({
          verdict: "inconclusive",
          interactive: { challenge: staged, bits: 12, ttl_ms: 60_000 },
        }),
        solveImpl: (_id, bits, signal) =>
          bits === 12
            ? new Promise<string>((_, reject) => {
                signal?.addEventListener("abort", () => reject(signal.reason));
              })
            : Promise.resolve("42"),
      });
      const done = reportFromFrame(deps);
      const b = await button();
      await vi.advanceTimersByTimeAsync(59_000);
      expect(messages).toHaveLength(2);
      const signal = (solve.mock.calls[1] as unknown[])[2] as AbortSignal;
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(signal.aborted).toBe(false);
      await vi.advanceTimersByTimeAsync(1_000);
      await done;
      expect(signal.aborted).toBe(true);
      expect(messages).toEqual([
        { type: "nazr:challenge", id: ID },
        { type: "nazr:interactive" },
        { type: "nazr:error", reason: "invalid" },
      ]);
      expect(b.textContent).toBe("Verification failed");
      press(b);
      await vi.advanceTimersByTimeAsync(1_000);
      expect(fetch).toHaveBeenCalledTimes(1);
      expect(messages).toHaveLength(3);
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    ["without ttl_ms", {}],
    ["with a string ttl_ms", { ttl_ms: "60000" }],
  ])("arms no expiry timer for an offer %s", async (_name, extra) => {
    vi.useFakeTimers();
    try {
      // An exp long past would have expired the box under the old wall-clock check.
      const staged = `${b64url(JSON.stringify({ id: ID, exp: 1, bits: 12 }))}.mac`;
      const { deps, fetch, messages } = makeDeps({
        search: "?k=nzr_x&i=1",
        fetchImpl: sequence(
          { verdict: "inconclusive", interactive: { challenge: staged, bits: 12, ...extra } },
          { verdict: "interactive", token: "t.o.k" },
        ),
      });
      const done = reportFromFrame(deps);
      const b = await button();
      await vi.advanceTimersByTimeAsync(24 * 60 * 60 * 1000);
      expect(messages).toHaveLength(2);
      press(b);
      await vi.advanceTimersByTimeAsync(0);
      await done;
      expect(fetch).toHaveBeenCalledTimes(2);
      expect(messages[2]).toEqual({ type: "nazr:token", token: "t.o.k" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("answers inconclusive without i=1 and never renders", async () => {
    const { deps, fetch, solve, messages } = makeDeps({ fetchImpl: sequence(OFFER) });
    await reportFromFrame(deps);
    expect(messages).toEqual([
      { type: "nazr:challenge", id: ID },
      { type: "nazr:error", reason: "inconclusive" },
    ]);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(solve).toHaveBeenCalledTimes(1);
    expect(document.querySelector("button")).toBeNull();
  });

  it("answers inconclusive with i=1 but no offer", async () => {
    const { deps, fetch, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence({ verdict: "inconclusive" }),
    });
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason: "inconclusive" });
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(document.querySelector("button")).toBeNull();
  });

  it("answers inconclusive with i=1 but no document", async () => {
    const { deps, fetch, messages } = makeDeps({
      search: "?k=nzr_x&i=1",
      fetchImpl: sequence(OFFER),
    });
    deps.doc = null;
    await reportFromFrame(deps);
    expect(messages[1]).toEqual({ type: "nazr:error", reason: "inconclusive" });
    expect(fetch).toHaveBeenCalledTimes(1);
  });
});
