# Recorded client captures

What real clients sent first on a TLS connection, as bytes. The parser tests read these files in place of hand-built vectors:

- `internal/tlsfp` `TestRecordedClientHellos` and `TestRecordedClientHelloDetails`
- `internal/h2fp` `TestRecordedPrefaces` and `TestRecordedHeaderOrders`
- `internal/classify` `TestRecordedClientsH2` (the browsers are not in the known-automation set; curl, Go and Node are)
- `internal/conn` uses the `.h2.hex` files as fuzz seeds

## Files

| File | Content |
|---|---|
| `<client>-<version>.hello.hex` | The TLS records that carry the ClientHello, as they were on the wire (record headers included). This is the input of `tlsfp.ReadClientHello` |
| `<client>-<version>.h2.hex` | The decrypted HTTP/2 bytes from the connection preface to the end of the first header block: preface, SETTINGS, WINDOW_UPDATE, any PRIORITY frames, HEADERS and its CONTINUATION frames. This is the input of `h2fp.Parser.Feed` |
| `expected.json` | JA4, JA3 hash and Akamai HTTP/2 string per capture, written by `decode.py --json` |
| `decode.py` | A decoder for both file kinds in Python, sharing no code with nazr |
| `record/main.go` | The recorder |

Hex is lowercase, 32 bytes to a line. Whitespace is ignored by the readers.

## What was recorded

All on 2026-12-31, on macOS 15.7.4 (build 24G517, arm64), over loopback, each client making one `GET https://localhost:8453/record/<name>`. The host name is `localhost`, not `127.0.0.1`, so that the clients send SNI.

| Capture | Client |
|---|---|
| `chromium-161.0.8219.4` | Playwright 1.66.1 Chromium, headless shell build 1260 (`HeadlessChrome/161.0.8219.4`) |
| `firefox-162.0.1` | Playwright 1.66.1 Firefox, build 1589 (headless) |
| `webkit-27.2` | Playwright 1.66.1 WebKit, build 2413 (headless) |
| `curl-8.7.1` | The system `/usr/bin/curl --http2`: curl 8.7.1, LibreSSL 3.3.6, nghttp2 1.64.0 |
| `go-1.26.12` | Go 1.26.12 `net/http` with `ForceAttemptHTTP2` (`record -get`) |
| `node-http2-26.15.1` | Node.js 26.15.1 `node:http2` (nghttp2 1.71.0), `request({":method": "GET", ":path": ...})` |
| `node-http2-path-first-26.15.1` | The same client, `request({":path": ...})` |
| `node-fetch-26.15.1` | Node.js 26.15.1 global `fetch` (undici 8.14.1) |

Limits of these captures:

- Playwright WebKit on macOS is not Safari. It uses the system TLS and HTTP stacks, but a Safari capture has to be taken by hand.
- The Chromium capture is the headless shell. Chromium puts its TLS extensions in a new random order on every connection and sends GREASE values, so another recording differs byte for byte and has a different JA3 hash. JA4 sorts the extensions and stays the same.
- `node:http2` sends the caller's pseudo-headers in the order of the headers object and then the ones it fills in. That is why there are two captures: `:method` then `:path` gives `m,p,a,s`, and `:path` alone gives `p,m,a,s`. A caller that sets `:authority` or `:scheme` itself gets another order, which was not recorded.
- The header blocks carry the request to the recorder (`:authority: localhost:8453`, the `/record/<name>` path). They hold nothing else from the machine.

## Where the expected values come from

`tshark` was not installed on the recording machine, so `expected.json` does not come from a third-party tool. It comes from `decode.py`, written for this purpose from the JA4 and JA3 definitions and RFC 9113 and RFC 7541. The Akamai string has no reference tool in any case: the script reads SETTINGS, WINDOW_UPDATE and PRIORITY frames and walks the first header block for the pseudo-header order. It skips regular fields without decoding them, so the header name orders in `TestRecordedHeaderOrders` are pinned from nazr's own parser and are a regression check only.

Two more checks were made on the day:

- Each client also made a request to a local `nazr serve` in terminate mode, built from the same tree, with a self-signed certificate. The `tls.ja4` and `h2.fingerprint` in the `/thumbmark` response were equal to `expected.json` for all seven clients. `/thumbmark` takes a POST, so `node:http2` was run there with `:method` first and with `:path` first, and nazr reported `m,p,a,s` and `p,m,a,s`.
- The JA4 cipher part of the Chromium capture, `8daaf6152771`, is the one of the FoxIO worked example that `TestJA4SpecExample` in `internal/tlsfp` pins (`t13d1516h2_8daaf6152771_e5627efa2ab1`): both list the same 15 cipher suites.

To check the TLS values with Wireshark's own JA4 and JA3 when `tshark` is available, capture the same clients on loopback and compare:

```bash
tshark -i lo0 -f 'tcp port 8453' -Y tls.handshake.type==1 -T fields -e tls.handshake.ja4 -e tls.handshake.ja3
```

## Recording again

From `apps/api`, with any certificate valid for `localhost`:

```bash
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
  -keyout /tmp/key.pem -out /tmp/cert.pem -subj /CN=localhost \
  -addext subjectAltName=DNS:localhost -days 1
go run -tags http2legacy ./testdata/captures/record -cert /tmp/cert.pem -key /tmp/key.pem -out testdata/captures
```

Then, from another shell, one request per client. The name after `/record/` is the file name, so put the client's version in it:

```bash
curl -ks --http2 https://localhost:8453/record/curl-8.7.1
go run -tags http2legacy ./testdata/captures/record -get https://localhost:8453/record/go-1.26.12
```

For a browser, open the URL in a new browser context that ignores certificate errors (Playwright: `browser.newContext({ ignoreHTTPSErrors: true })`, then `page.goto(url)`). The request must be the first on its connection. Afterwards:

```bash
python3 testdata/captures/decode.py --json > testdata/captures/expected.json
go test -tags http2legacy ./internal/tlsfp ./internal/h2fp ./internal/classify ./internal/conn
```

A new client needs a row in the table above. Remove the files of a version that is replaced, and update the file names the tests mention.

The recorder terminates TLS with `crypto/tls` and serves HTTP/2 with `x/net/http2`, with session tickets off as in nazr. It uses none of nazr's parsers.
