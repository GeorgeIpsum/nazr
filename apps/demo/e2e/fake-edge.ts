import { createServer, request, type Server } from "node:http";

export const EDGE_SECRET_HEADER = "x-origin-verify";
export const EDGE_SECRET = "e2e-e2e-e2e-e2e-e2e";

/** The headers only the edge may set. A viewer-sent copy is dropped. */
const EDGE_ONLY = new Set([
  "cloudfront-viewer-header-order",
  "cloudfront-viewer-header-count",
  "cloudfront-viewer-address",
  "cloudfront-viewer-ja4-fingerprint",
  "cloudfront-viewer-ja3-fingerprint",
  "cloudfront-viewer-tls",
  EDGE_SECRET_HEADER,
]);

/**
 * Forwards every request on 127.0.0.1:listenPort to 127.0.0.1:originPort with the
 * headers a CloudFront distribution adds. Resolves once the server listens.
 */
export function startFakeEdge(listenPort: number, originPort: number): Promise<Server> {
  const server = createServer((req, res) => {
    const names: string[] = [];
    const headers: string[] = [];
    for (let i = 0; i < req.rawHeaders.length; i += 2) {
      const name = req.rawHeaders[i];
      if (EDGE_ONLY.has(name.toLowerCase())) continue;
      names.push(name);
      headers.push(name, req.rawHeaders[i + 1]);
    }
    headers.push(
      "CloudFront-Viewer-Header-Order",
      names.join(":"),
      "CloudFront-Viewer-Header-Count",
      String(names.length),
      "CloudFront-Viewer-Address",
      `${req.socket.remoteAddress}:${req.socket.remotePort}`,
      "CloudFront-Viewer-JA4-Fingerprint",
      "t13d1516h2_8daaf6152771_02713d6af862",
      "CloudFront-Viewer-JA3-Fingerprint",
      "e7d705a3286e19ea42f587b344ee6865",
      "CloudFront-Viewer-TLS",
      "TLSv1.3:TLS_AES_128_GCM_SHA256:fullHandshake",
      EDGE_SECRET_HEADER,
      EDGE_SECRET,
    );

    // A flat name/value array keeps the viewer's order, case and repeated lines.
    const upstream = request(
      { host: "127.0.0.1", port: originPort, method: req.method, path: req.url, headers },
      (origin) => {
        res.writeHead(origin.statusCode ?? 502, origin.statusMessage, origin.rawHeaders);
        origin.on("error", () => res.destroy());
        origin.pipe(res);
      },
    );
    // The origin is not up yet during the readiness probe: answer 502, as an edge would.
    upstream.on("error", () => {
      if (res.headersSent) res.destroy();
      else res.writeHead(502).end();
    });
    res.on("close", () => {
      if (!res.writableFinished) upstream.destroy();
    });
    req.pipe(upstream);
  });

  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(listenPort, "127.0.0.1", () => {
      server.off("error", reject);
      resolve(server);
    });
  });
}
