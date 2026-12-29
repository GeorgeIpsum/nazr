import { type DeviceProof, getDeviceProof } from "@nazr/widget";

declare global {
  interface Window {
    __nazrGetProof: (o?: {
      bind?: string;
      fallback?: boolean;
      timeoutMs?: number;
    }) => Promise<DeviceProof | null>;
  }
}

const q = new URLSearchParams(location.search);
const apiKey = q.get("key") ?? "";
const endpoint = q.get("endpoint") ?? "";
const status = document.getElementById("status") as HTMLElement;

window.__nazrGetProof = async ({ bind, fallback, timeoutMs } = {}) => {
  status.textContent = "asking nazr for a device proof…";
  const proof = await getDeviceProof({
    endpoint,
    apiKey,
    bind,
    timeoutMs,
    // A real host would call its own fingerprinting client here.
    fallback: fallback
      ? async () => ({ fingerprint: "fallback-fp", visitorId: "fallback-vid" })
      : undefined,
  });
  status.textContent = proof
    ? `fingerprint ${proof.fingerprint} (source ${proof.source}, ${proof.token ? "signed" : "no token"})`
    : "no device proof";
  return proof;
};
