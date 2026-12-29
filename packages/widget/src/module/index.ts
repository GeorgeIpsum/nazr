// getDeviceProof: the widget's hidden frame as one function call. This directory
// stands alone: it imports nothing from the rest of the package.

export interface DeviceProofOptions {
  /** The nazr origin, for example https://nazr.example.com. */
  endpoint: string;
  /** The public nzr_ key. */
  apiKey: string;
  /** Signed into the token as its bind claim: 1 to 128 of A-Z a-z 0-9 . _ ~ - */
  bind?: string;
  /** How long to wait for the frame. Default 10000, clamped to 1000..60000. */
  timeoutMs?: number;
  /** Called only when the frame gives no fingerprint. */
  fallback?: () => Promise<{ fingerprint: string; visitorId?: string } | null>;
  /** How long to wait for the fallback. Default 5000, clamped to 0..30000; 0 never calls it. */
  fallbackTimeoutMs?: number;
}

export interface DeviceProof {
  fingerprint: string;
  visitorId?: string;
  /** The signed token. Without one, fingerprint is unverified. */
  token?: string;
  /** Where fingerprint comes from; the two sources give different values for one device. */
  source: "frame" | "fallback";
}

function clamp(value: unknown, fallback: number, min: number, max: number): number {
  if (typeof value !== "number" || Number.isNaN(value)) return fallback;
  return Math.min(Math.max(value, min), max);
}

function matches(pattern: RegExp, value: unknown): value is string {
  return typeof value === "string" && pattern.test(value);
}

/** The result a frame message stands for: null for the fallback, undefined when not terminal. */
function readMessage(data: unknown): DeviceProof | null | undefined {
  if (typeof data !== "object" || data === null) return undefined;
  const { type, token, fingerprint, visitorId } = data as Record<string, unknown>;
  if (type !== "nazr:token" && type !== "nazr:error") return undefined;
  if (!matches(/^[0-9a-f]{32}$/, fingerprint)) return null;
  if (type === "nazr:error") return { fingerprint, source: "frame" };
  if (typeof token !== "string" || token === "") return null;
  return {
    fingerprint,
    ...(matches(/^[0-9A-HJKMNP-TV-Z]{26}$/, visitorId) && { visitorId }),
    token,
    source: "frame",
  };
}

/** Mounts the frame and waits for its terminal message; null when there is no usable one. */
function askFrame(src: URL, timeoutMs: number): Promise<DeviceProof | null> {
  return new Promise((resolve) => {
    const host = document.createElement("div");
    const iframe = document.createElement("iframe");
    const settle = (proof: DeviceProof | null) => {
      window.removeEventListener("message", onMessage);
      clearTimeout(timer);
      host.remove();
      resolve(proof);
    };
    const onMessage = (event: MessageEvent) => {
      // A detached frame has a null contentWindow, which must not match a null source.
      if (!event.source || event.source !== iframe.contentWindow) return;
      if (event.origin !== src.origin) return;
      const proof = readMessage(event.data);
      if (proof !== undefined) settle(proof);
    };
    const timer = setTimeout(() => settle(null), timeoutMs);
    try {
      window.addEventListener("message", onMessage);
      iframe.src = src.href;
      iframe.width = "0";
      iframe.height = "0";
      iframe.style.position = "absolute";
      iframe.style.width = "0";
      iframe.style.height = "0";
      iframe.style.border = "0";
      iframe.setAttribute("aria-hidden", "true");
      iframe.title = "nazr";
      host.attachShadow({ mode: "closed" }).appendChild(iframe);
      (document.body ?? document.documentElement).appendChild(host);
    } catch {
      settle(null);
    }
  });
}

/** Asks the host's fallback, for at most timeoutMs. May reject. */
async function askFallback(
  fallback: DeviceProofOptions["fallback"],
  timeoutMs: number,
): Promise<DeviceProof | null> {
  if (!fallback || timeoutMs === 0) return null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const expired = new Promise<null>((resolve) => {
      timer = setTimeout(() => resolve(null), timeoutMs);
    });
    const result = await Promise.race([fallback(), expired]);
    if (typeof result?.fingerprint !== "string" || result.fingerprint === "") return null;
    return {
      fingerprint: result.fingerprint,
      ...(typeof result.visitorId === "string" && { visitorId: result.visitorId }),
      source: "fallback",
    };
  } finally {
    clearTimeout(timer);
  }
}

/**
 * Fingerprints this device in a hidden frame on the nazr origin and resolves once with the result:
 * the frame's identifiers and signed token, the frame's fingerprint alone when no token was issued,
 * the fallback's result when the frame gave none, or null. Never rejects. Each call is
 * independent; call again for a fresh token.
 */
export async function getDeviceProof(options: DeviceProofOptions): Promise<DeviceProof | null> {
  try {
    if (typeof document === "undefined") return null;
    const { endpoint, apiKey, bind, timeoutMs, fallback, fallbackTimeoutMs } = options;
    const src = new URL("/widget/v1/frame", endpoint);
    if (src.protocol !== "https:" && src.protocol !== "http:") return null;
    if (typeof apiKey !== "string" || apiKey === "") return null;
    src.searchParams.set("k", apiKey);

    let proof: DeviceProof | null = null;
    if (bind !== undefined && !matches(/^[A-Za-z0-9._~-]{1,128}$/, bind)) {
      console.error("nazr: bind must be 1 to 128 characters from A-Z a-z 0-9 . _ ~ -");
    } else {
      if (bind !== undefined) src.searchParams.set("b", bind);
      proof = await askFrame(src, clamp(timeoutMs, 10_000, 1000, 60_000));
    }
    return proof ?? (await askFallback(fallback, clamp(fallbackTimeoutMs, 5000, 0, 30_000)));
  } catch {
    return null;
  }
}
