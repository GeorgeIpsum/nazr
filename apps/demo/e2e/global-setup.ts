import { type ChildProcess, execFile, execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import type { Server } from "node:http";
import net from "node:net";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { EDGE_SECRET, EDGE_SECRET_HEADER, startFakeEdge } from "./fake-edge";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const bin = join(root, "apps/api/bin/nazr");
const compose = join(root, "deploy/compose/docker-compose.yml");
const ENDPOINT = "https://127.0.0.1:8443";
const PROXIED_ENDPOINT = "http://127.0.0.1:8445";
const widgetDir = join(root, "packages/widget/dist");
const DEFAULT_DB = "postgres://nazr:nazr@localhost:5432/nazr?sslmode=disable";

function portInUse(port: number): Promise<boolean> {
  return new Promise((res) => {
    const s = net.connect({ port, host: "127.0.0.1" });
    s.once("connect", () => {
      s.destroy();
      res(true);
    });
    s.once("error", () => res(false));
  });
}

async function stop(child: ChildProcess | undefined): Promise<void> {
  if (!child || child.exitCode !== null) return;
  child.kill("SIGTERM");
  await new Promise<void>((r) => {
    const t = setTimeout(() => {
      child.kill("SIGKILL");
      r();
    }, 5000);
    child.once("exit", () => {
      clearTimeout(t);
      r();
    });
  });
}

/** Waits for url to answer 200 while child is still running. */
async function waitReady(url: string, child: ChildProcess): Promise<void> {
  const deadline = Date.now() + 60_000;
  for (;;) {
    if (child.exitCode !== null) throw new Error(`API process exited during startup (${url})`);
    try {
      // Ignore the self-signed certificate for the readiness probe only. Not execFileSync:
      // the fake edge runs in this process and could not answer while it blocks.
      const { stdout } = await promisify(execFile)("curl", [
        "-ksS",
        "-o",
        "/dev/null",
        "-w",
        "%{http_code}",
        url,
      ]);
      if (stdout === "200") break;
    } catch {
      // not up yet
    }
    if (Date.now() > deadline) throw new Error(`API did not become ready in 60s (${url})`);
    await new Promise((r) => setTimeout(r, 500));
  }
}

export default async function globalSetup(): Promise<() => Promise<void>> {
  let startedCompose = false;
  let api: ChildProcess | undefined;
  let proxiedApi: ChildProcess | undefined;
  let edge: Server | undefined;
  const tmp = mkdtempSync(join(tmpdir(), "nazr-e2e-"));

  const teardown = async (): Promise<void> => {
    edge?.close();
    edge?.closeAllConnections();
    await stop(proxiedApi);
    await stop(api);
    if (startedCompose) {
      execFileSync("docker", ["compose", "-f", compose, "--profile", "dev", "down", "-v"], {
        stdio: "inherit",
      });
    }
    rmSync(tmp, { recursive: true, force: true });
  };

  try {
    if (!existsSync(join(widgetDir, "manifest.json"))) {
      throw new Error(
        `${widgetDir} is missing; run \`pnpm build --filter=@nazr/widget\` before the demo e2e`,
      );
    }

    let dbUrl = process.env.NAZR_E2E_DATABASE_URL;
    if (!dbUrl) {
      if (await portInUse(5432)) {
        throw new Error(
          "NAZR_E2E_DATABASE_URL is unset and something already listens on 5432; set NAZR_E2E_DATABASE_URL explicitly",
        );
      }
      execFileSync(
        "docker",
        [
          "compose",
          "-f",
          compose,
          "--profile",
          "dev",
          "up",
          "-d",
          "--wait",
          "postgres",
          "postgres-dev-port",
        ],
        { stdio: "inherit" },
      );
      startedCompose = true;
      dbUrl = DEFAULT_DB;
    }

    // Always, not only when bin/nazr is missing: a binary left from before a Go
    // change would let the suite pass without testing the current code. Go's
    // build cache makes this quick when nothing changed. The package script also
    // sets the http2legacy tag, without which the h2 fingerprint is lost.
    execFileSync("pnpm", ["--filter", "@nazr/api", "build"], { cwd: root, stdio: "inherit" });

    const cert = join(tmp, "cert.pem");
    const key = join(tmp, "key.pem");
    execFileSync(
      "openssl",
      [
        "req",
        "-x509",
        "-newkey",
        "ec",
        "-pkeyopt",
        "ec_paramgen_curve:prime256v1",
        "-nodes",
        "-keyout",
        key,
        "-out",
        cert,
        "-subj",
        "/CN=localhost",
        "-addext",
        "subjectAltName=DNS:localhost,IP:127.0.0.1",
        "-days",
        "1",
      ],
      { stdio: "ignore" },
    );

    const env = {
      ...process.env,
      NAZR_DATABASE_URL: dbUrl,
      NAZR_TLS_MODE: "terminate",
      NAZR_TLS_CERT_FILE: cert,
      NAZR_TLS_KEY_FILE: key,
      NAZR_LISTEN_ADDR: "127.0.0.1:8443",
      NAZR_HTTP_ADDR: "off", // empty would fall back to the :80 default
      NAZR_METRICS_ADDR: "127.0.0.1:19090",
      NAZR_DATA_DIR: join(tmp, "data"),
      NAZR_LISTS_DISABLE: "maxmind,apple,tor,datacenter,vpn,ja4db",
      NAZR_AUTO_MIGRATE: "true",
      NAZR_CORS_ORIGINS: "*",
      NAZR_LOG_FORMAT: "text",
      NAZR_ADMIN_TOKEN: "e2e-admin",
      NAZR_WIDGET_DIR: widgetDir,
      NAZR_POW_BITS: "12",
      // Any danger point makes a report inconclusive, so the interactive e2e can
      // earn one by dropping a single header.
      NAZR_WIDGET_PASS_MAX_DANGER: "0",
    };
    execFileSync("mkdir", ["-p", env.NAZR_DATA_DIR]);

    api = spawn(bin, ["serve"], { env, stdio: ["ignore", "inherit", "inherit"] });

    await waitReady(`${ENDPOINT}/readyz`, api);

    const created = execFileSync(bin, ["keys", "create", "--label", "e2e"], { env }).toString();
    const lines = created.split("\n");
    const apiKey = lines[0].trim();
    if (!apiKey) throw new Error("keys create printed no key");
    const secret = (lines[1] ?? "").trim();
    if (!/^nzs_[a-z2-7]{52}$/.test(secret)) throw new Error("keys create printed no widget secret");
    process.env.NAZR_E2E_SECRET = secret;
    process.env.NAZR_E2E_KEY = apiKey;
    process.env.NAZR_E2E_ENDPOINT = ENDPOINT;
    process.env.NAZR_E2E_ADMIN_TOKEN = "e2e-admin";

    // The same API in proxied mode, reached only through the fake edge. It shares the
    // database, so the key above works for both.
    const proxiedEnv = {
      ...env,
      NAZR_TLS_MODE: "proxied",
      NAZR_LISTEN_ADDR: "127.0.0.1:8444",
      NAZR_METRICS_ADDR: "off",
      NAZR_DATA_DIR: join(tmp, "data-proxied"),
      NAZR_PROXY_PRESET: "cloudfront",
      NAZR_PROXY_SECRET_HEADER: EDGE_SECRET_HEADER,
      NAZR_PROXY_SECRET: EDGE_SECRET,
      NAZR_TRUSTED_PROXIES: "127.0.0.1/32",
    };
    execFileSync("mkdir", ["-p", proxiedEnv.NAZR_DATA_DIR]);
    // A leftover process here would answer the readiness probe in place of the new one.
    if (await portInUse(8444)) {
      throw new Error("something already listens on 8444; the proxied API needs that port");
    }
    proxiedApi = spawn(bin, ["serve"], {
      env: proxiedEnv,
      stdio: ["ignore", "inherit", "inherit"],
    });
    edge = await startFakeEdge(8445, 8444);
    await waitReady(`${PROXIED_ENDPOINT}/readyz`, proxiedApi);
    process.env.NAZR_E2E_PROXIED_ENDPOINT = PROXIED_ENDPOINT;
  } catch (e) {
    await teardown();
    throw e;
  }
  return teardown;
}
