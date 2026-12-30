# JA4+ architecture: FoxIO-licensed methods behind a build-time flag and off `main`, trusted proxied mode, inline TCP capture

Date: 2026-12-25
Status: draft for the owner, amended three times on 2026-12-25. The first amendment followed the owner's decision that FoxIO-licensed methods are off by default. The second followed the owner's decision that all FoxIO-related code leaves `main` for a separate branch. The third followed the owner's instruction that every mention of a FoxIO-licensed method and its use says that the method is behind a build-time feature flag and is not part of the public build without a usage or licensing agreement with FoxIO (section 12.3). Phase 0 and Phase A are ready for planning on `main`, in that order. Section 19.2 decision 6 is confirmed before Phase A is released and does not hold up its plan. The capture half of Phase B is specified for `main`, implements no FoxIO-licensed method, and is not built before FoxIO answers the question of section 9.2. Everything that implements or derives from a FoxIO-licensed method is flagged work, as defined below: behind the build-time feature flag, on the branch `ja4plus` and not on `main`, not part of the public build, and not built without a usage or licensing agreement with FoxIO. The design of flagged work was removed from this document on 2026-12-25 and is kept privately with the branch (section 22).
Parent spec: [2026-10-21-nazr-design.md](2026-10-21-nazr-design.md)

Every statement about AWS, the Linux kernel or the JA4+ suite in this document carries one of three statuses. **Verified** means a primary source was read on 2026-12-25 and section 21 names it. **Inferred** means the statement follows from verified facts or from nazr's code and no source states it. **Unverified** means no primary source was found, and section 15.1 names the test that settles it. Where the design must choose before a test has run, it states an **assumption** and names the test. Statements about nazr's own code were checked against the tree at `bee57e3` and, for the second amendment, at `7630a75`, which differs from it only in `pnpm-workspace.yaml`. "Today" in this document means that tree, which is before Phase 0.

In this document the **FoxIO-licensed methods** are every JA4+ method other than JA4: JA4H, JA4T, JA4TS, JA4TScan, JA4S, JA4X, JA4L, JA4LS, JA4SSH, JA4D, JA4N and the rest. They are under the FoxIO License 1.1. JA4 is BSD 3-Clause and is not one of them. One rule covers every mention of these methods in nazr. The owner set it on 2026-12-25 (section 12.3):

> **FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO.**

The terms of the rule, as this document uses them:

- **The flag** is the build-time feature flag: the Go build tag `ja4plus`, with the runtime setting `NAZR_JA4PLUS` under it. A FoxIO-licensed method is compiled only when the tag is set, and runs only when the setting is also on.
- **The public build** is `main`, every binary built from it, every release and every published image. The flag and the code behind it are not on `main`. They belong to the branch `ja4plus`, which is not pushed publicly (section 7.7). After Phase 0 the public build has no FoxIO-licensed method, in source or compiled, and no flag for one.
- **An agreement with FoxIO** is a usage or licensing agreement with FoxIO that covers the use in question. An answer from FoxIO that is not such an agreement does not meet the condition. Asking FoxIO in writing is still the next step (section 12.5).
- **Flagged** is the short form. "Flagged", "flagged work" and "behind the flag" each mean all of the following: behind the build-time feature flag, on the branch `ja4plus` and not on `main`, not part of the public build, and not built, enabled, shipped or published without an agreement with FoxIO.

Today JA4H is compiled into `main` and into the v0.1.0 image with no flag. Phase 0 removes it. Every sentence in this document that describes JA4H in `main` describes that state before Phase 0.

This document does not describe the design of flagged work. That design was removed from it on 2026-12-25 and is kept privately with the branch (section 22). Where the text for `main` would otherwise be unclear, it says that an area has flagged work and does not describe it.

## 1. Purpose

nazr computes two members of the JA4+ suite today: JA4 from the TLS ClientHello and JA4H from the HTTP request. JA4H is a FoxIO-licensed method. It is compiled into `main` with no flag today, and Phase 0 removes it. The suite has fifteen named methods. This document gives every one of them a disposition, so that "JA4+ support" stops being an open-ended request, and it designs the work on `main` that follows from those dispositions.

0. **Phase 0: FoxIO-method code leaves `main`.** Every method of the suite except JA4 is under the FoxIO License 1.1. The owner decided on 2026-12-25 that none of them is used without a licence, that the code moves to a separate branch, and that in nazr these methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO (section 12). Phase 0 removes the JA4H implementation and its tests from `main`. `header.ja4h` leaves the thumbmark hash, so every thumbmark changes once. `main` gains no build tag, no setting and no stub for it: the flag and the code behind it are on the branch.
1. **Phase A: a proxied mode that can be trusted behind a CDN.** A deployment whose only public entry is a CDN in front of an application load balancer needs nazr's `proxied` mode. The mode cannot be used there safely today, for two reasons found in the code. It trusts the fingerprint and client-address headers from any peer (`proxiedJA4`, `apps/api/internal/server/thumbmark.go`; `ClientIP`, `apps/api/internal/server/clientip.go`). It also builds `header.order` from the proxy's own HTTP/1.1 request, so the names a CDN adds are part of every thumbmark and a change to the CDN's header set changes every thumbmark. Phase A fixes both and lets nazr use the header order and client address that an edge reports.
2. **Phase B: inline TCP capture.** The TTL and a round-trip time are kernel values of the visitor's own TCP connection and can be read from the accepted socket without packet capture. Both are stored on events and never enter the thumbmark. This half is specified for `main`. JA4T and what derives from it are flagged work: behind the flag, and not part of the public build without an agreement with FoxIO.
3. **Phase C: sensor ingest.** The methods that need a packet sensor are not computed by nazr. Phase C is the optional ingest of readings from an external sensor. The readings are outputs of FoxIO-licensed methods, so the phase is flagged work: behind the flag, and not part of the public build without an agreement with FoxIO. It is not built, and its design is not part of this document (section 10).

The work is ordered this way because Phase 0 carries out a decision that is already made and is cheapest before anything is deployed, and Phase A is the only other part a deployment behind an edge needs. The capture half of Phase B is not built before FoxIO answers the question of section 9.2. Phase C and the other flagged items are not built without an agreement with FoxIO.

## 2. What was corrected during research

Three statements made while this direction was being agreed were wrong or stronger than their source. Each is corrected here so that nobody plans against it.

- **AWS Network Firewall cannot be a JA4S, JA4X or JA4SSH sensor.** It matches `ja3.hash`, `ja3s.hash` and `ja4.hash` in rules (verified). It shows `tls.ja4` and `tls.sni` only on flows that match an alerting rule, and it has no general TLS or SSH metadata log (verified). Its engine, Suricata 8.0.3, has no keyword for JA4S, JA4X, JA4SSH or JA4T (verified indirectly, from the Suricata keyword list). A deployable passive sensor for those methods is Zeek with FoxIO's package (verified). FoxIO's Wireshark plugin is verified to cover them as well, and it is an analysis tool and not a sensor.
- **nazr's proxied mode has no proxy authentication today.** No setting and no code checks the peer or a shared secret. `NAZR_TRUSTED_PROXIES` is used only to skip hops while walking the client-IP header, and the peer itself is never tested against it. `docs/protocol.md` already says so: "Headers are trusted regardless of the peer". The origin-secret check in section 8.2 is new code, not configuration of something that exists.
- **Whether a Fargate task can capture packets is unverified.** The direction as agreed assumed that Fargate does not grant the capabilities packet capture needs. What is verified is only that a task can add no capability except `SYS_PTRACE` (section 6.1).

## 3. Goals, non-goals, anti-goals

### Goals

- The public build, which is `main`, every build made from it and every image published from it, contains no implementation of a FoxIO-licensed method, in source or compiled (section 7). Such a method exists in nazr only behind the flag.
- A request in proxied mode yields edge-supplied fingerprints and a client address only when the request provably came through the edge.
- In proxied mode behind an edge, `header.order` describes the browser's request and not the edge's request to the origin, whenever the edge reports the browser's header order.
- A change to the set of headers an edge adds does not change any thumbmark.
- The IP TTL and a round-trip time are recorded per event in terminate and plain modes on Linux, without any privilege, when the operator turns the capture on (specified for `main`, not built before FoxIO answers the question of section 9.2).
- Every JA4+ method has a written disposition.
- Existing deployments that set none of the new variables behave exactly as they do today, with the exceptions listed in section 17.

### Non-goals

- QUIC and HTTP/3 fingerprinting, including JA4 with the `q` prefix computed by nazr. This stays a non-goal of the parent spec.
- An HTTP/2 fingerprint, the TLS extension list, the cipher list, groups or signature algorithms in proxied mode. An edge that terminates TLS does not report them (section 8.8).
- A Terraform or Compose packaging of nazr behind CloudFront. Phase A delivers a deployment guide and a smoke pass. `deploy/terraform/aws` keeps its NLB passthrough design.
- Consuming `CloudFront-Viewer-Country`, `CloudFront-Viewer-ASN` or `CloudFront-Viewer-TLS-Details`. Geo and ASN keep coming from `ipintel`.
- A JA4L-format string, in any build. Section 9.4 says why.
- Validation of a JA4 that a client reports in a `/beacon` body. That path is unchanged.
- Computing JA4S, JA4X, JA4SSH, JA4TS, JA4LS, JA4D, JA4D6, JA4N or any active-scan fingerprint, in any build (section 5).
- A design on `main` whose only reason is the branch. `main` has no build tag, no stub package and no setting for FoxIO-licensed methods. The flag and everything behind it are on the branch. The one exception is the exported `EffectiveOrder` (section 7.2).

### Anti-goals

- No FoxIO-licensed method is on `main` or in any other part of the public build. The flag such a method sits behind is on the branch with it. A runtime switch or a build tag on `main` does not meet this, because the source would still be there (section 12.3).
- nazr never runs a packet sensor. No pcap, no eBPF, no raw sockets, no added Linux capability.
- No new key enters the thumbmark. Nothing in this document adds a key to the map `serverComponents` returns.
- No request is rejected for failing the edge trust check. Load balancer health checks and private callers arrive without the secret and must keep working. An untrusted request is served, marked, and never earns a widget verdict better than `inconclusive` (section 8.2).

## 4. Constraints

### 4.1 The three cross-language invariants

The repository's `CLAUDE.md` names three things that must stay in lockstep between the Go server and the TypeScript client. This design changes no rule and no hashing code. It regenerates the fixtures once.

| Invariant | What this design does | How to check |
|---|---|---|
| Stabilization rules: `packages/thumbmark/src/options.ts` (`stabilizationExclusionRules`) mirrored by `apps/api/internal/fingerprint/rules.go` | No rule is added, removed or changed on either side. No new component key exists for a rule to name, and neither file names `ja4h` (checked). | The diff of the implementation touches neither file. |
| Stable stringify and hashing: `apps/api/internal/fingerprint`, `internal/jsnum`, `surrogate.go` | Untouched. Every value placed in an existing component keeps its existing type: `header.order` stays a list of lowercase strings, `tls.ja4` stays a string. | The diff touches none of these packages. |
| Fixtures: `apps/api/testdata/fixtures/*.json`, generated by `pnpm --filter @nazr/thumbmark fixtures` | Regenerated once, in Phase 0: the generator's sample `header` component loses its `ja4h` value (section 7.4). Nothing else in this document changes them, because nothing in the client's stringify, hash or filter code changes. | After Phase 0, regenerating produces no diff. CI already fails on drift. |

**Nothing new enters the hash.** The TTL, the round-trip time, the client port, the edge-trusted flag, the edge TLS string and the edge JA3 are all written to event columns and are never placed in the map `serverComponents` returns. Anything in that map is hashed, returned as `components` and stored under `NAZR_STORE_COMPONENTS` (`thumbmark.go`, `handleThumbmark`), so keeping a value out of the map is what keeps it out of the hash.

**The hash content of existing keys changes in three places.**

1. `header.ja4h` is absent in every mode in the public build (section 7.3). JA4H is flagged. This applies to every deployment that upgrades.
2. `tls` is omitted under `NAZR_PROXY_HASH_TLS=false`, which the `cloudfront` preset selects (section 8.6).
3. `header.order` is built from the edge-reported order, or from the sniffed order with edge-added names removed (section 8.5).

The first removes one field from a component. The other two change which values existing keys hold, in proxied mode and only when a new setting is set. None adds a key, so none needs a stabilization rule.

Neither client computes a hash when the API answers with a thumbmark: `getThumbmark` returns the server's thumbmark and hashes locally only when the API result has none (`packages/thumbmark/src/functions/index.ts`). The agreement that must hold is the one `apps/demo/e2e/hash-agreement.spec.ts` computes itself: the hash of the stable-stringified `components` the client ends with (its own components merged with the filtered server components from the response) equals the server's thumbmark. It holds as long as the server hashes exactly the server components it returns. Section 8.6 states that as a rule for the builder.

### 4.2 Other constraints

- Component keys and option names are wire format. The stock `@thumbmarkjs/thumbmarkjs` client must keep working by setting only `api_endpoint` (`apps/demo/e2e/stock-client.spec.ts`).
- The binary is built with `CGO_ENABLED=0` for `linux/amd64` and `linux/arm64` and is developed on macOS. Socket-option code needs a Linux build tag and a stub elsewhere.
- The image is distroless and runs as uid 65532 with no added capability.
- nazr has one public listener and one router. Edge trust is therefore decided per request, not per listener.
- All configuration is `NAZR_*` environment variables in `apps/api/internal/config/config.go`, documented in `docs/configuration.md`. An empty value counts as unset, because the env library applies the default (comment on `AddrOff` in `config.go`).
- The repository is GPL-3.0. Section 12 covers what that means for the FoxIO-licensed methods.

## 5. Scope: the disposition of every JA4+ method

FoxIO's README lists fifteen methods and its licensing paragraph names a sixteenth, JA4L-Delta (verified, FoxIO README, repository last changed 2026-12-17). The licence's "Software" line names two more, JA4SScan and JA4E, which are documented nowhere else (verified). Every method except JA4 and JA4H has no prose specification. Their definitions come from FoxIO's diagrams and the Zeek reference code (verified).

| Method | What it fingerprints | Disposition | Reason |
|---|---|---|---|
| JA4 | TLS client, from the ClientHello | **Built.** In the hash in terminate mode. Read from an edge header in proxied mode. | `internal/tlsfp`. BSD 3-Clause (section 12). The forms `ja4_o` and `ja4_ro` stay computed and unemitted, and whether to drop them is not decided here. |
| JA4H | HTTP client | **Removed from `main`** (Phase 0, section 7). **Flagged**: behind the build-time flag on the branch `ja4plus` (section 22). It is not part of the public build and is not built without a usage or licensing agreement with FoxIO. | `internal/httpfp` today, compiled into `main` with no flag until Phase 0. Under the FoxIO License 1.1 (section 12). |
| JA4T | TCP client, from the client's SYN | **Flagged**: behind the build-time flag on the branch `ja4plus`, not on `main`, not part of the public build, and not built without a usage or licensing agreement with FoxIO (section 22). | Under the FoxIO License 1.1 (section 12). |
| JA4L | Client latency and distance, from packet timestamps and TTL | **Not emitted**, in the public build or behind the flag. Phase B stores the kernel's round-trip time and the TTL under their own names on `main` (section 9.2). | JA4L is defined from packet timestamps (verified). The kernel value is a smoothed estimate (inferred). Section 9.4. |
| JA4L-Delta | Ratio of application-handshake latency to TCP latency | **Not computed**, in any build. | It needs the same packet timestamps as JA4L. It is defined only in the Zeek code and has no prose specification (verified). |
| JA4S | TLS server response, from the ServerHello | **Sensor-only.** | At nazr's position it would fingerprint nazr's own ServerHello, which describes Go's TLS stack and not the visitor. |
| JA4X | X.509 certificate generation | **Sensor-only.** | It applies to nazr only for client certificates, and nazr does not request them. Certificates are encrypted in TLS 1.3, so a passive sensor sees them only for TLS 1.2 and earlier (verified, FoxIO blog). |
| JA4SSH | SSH session behaviour | **Sensor-only.** | It needs SSH flows. nazr serves HTTP. |
| JA4TS | TCP server response, from the SYN-ACK | **Sensor-only.** | It is nazr's own SYN-ACK, produced by the host kernel. It varies with the client's SYN options (verified), so it says nothing that JA4T does not. |
| JA4LS | Server latency | **Sensor-only.** | It measures from an observation point between client and server. nazr is the server. |
| JA4D, JA4D6 | DHCPv4 and DHCPv6 clients | **Sensor-only.** | LAN protocols. They never reach an HTTP server. |
| JA4N | NTP | **Sensor-only.** | UDP port 123. It never reaches an HTTP server. |
| JA4TScan | Active TCP server scan | **Out of scope.** | Active scanning of other hosts is not what nazr does. |
| JA4Scan-TLS, JA4Scan-QUIC | Active TLS and QUIC server scans | **Out of scope.** | Same reason. The source is not public (verified, FoxIO blog of 2026-09-30). |
| JA4SScan, JA4E | Not documented | **Out of scope.** | Named only in the licence's "Software" line. No definition exists to implement (verified). |
| JA4 over QUIC (`q` prefix) | TLS client over QUIC | **Deferred** with QUIC and HTTP/3. | Existing non-goal of the parent spec. `tlsfp.Fingerprint` already accepts the transport byte `'q'`, and only `'t'` is ever passed (`internal/conn/peek.go`). |

"Sensor-only" means nazr does not compute the method in any build, and the public build does not store it. The one exception is Phase C (section 10), which is flagged work: it is behind the flag and is not part of the public build without an agreement with FoxIO. JA4S, JA4X and JA4SSH records describe servers and SSH sessions. They belong in the sensor's own log store.

## 6. Approaches

### 6.1 Everything inside nazr, by packet capture

A pcap or eBPF capture beside the server could compute every passive method. Rejected for two reasons that hold on every platform. It would turn the single unprivileged binary into a network sensor. Most of the suite describes servers or other protocols, so nazr would collect data that is unrelated to its visitors. A third reason is specific to AWS Fargate and is weaker: a task there can add only `SYS_PTRACE` (verified, ECS API reference), so a capability that capture needs cannot be added, but whether a task's default capability set already permits packet capture is unverified.

### 6.2 Chosen: socket-level capture inline, a hardened proxied mode, optional sensor ingest

- No FoxIO-licensed method is on `main` or in the public build (section 7). The methods exist only behind the build-time flag, on a branch that is not published (section 22), and are not built without an agreement with FoxIO.
- What describes the visitor's own connection is captured inline from the socket: the TTL from the saved SYN and the round-trip time from `TCP_INFO`. `TCP_SAVE_SYN` needs no capability according to the kernel source (verified from source only). That reading `TCP_INFO` needs none is inferred. JA4T is flagged work and not part of the public build.
- Proxied mode is hardened and extended for edges that terminate TLS.
- Optional ingest of readings from an external sensor is flagged work that is not part of the public build (section 10). nazr never runs the sensor.

It is chosen because each part sits where its data is visible, and the socket capture and the proxied mode need nothing from the deployment beyond what nazr already needs.

### 6.3 nazr unchanged, all TCP and latency signals from an external sensor

Rejected for two reasons. The common deployment (one host, Compose) has no sensor. The join between a sensor record and an event needs the client's source port, and nazr does not store it today (`events` has no port column).

## 7. Phase 0: FoxIO-method code leaves `main`

### 7.1 The decision and the facts it rests on

The owner decided on 2026-12-25 that JA4H and every JA4+ method other than JA4 are not used without a licence, and that all FoxIO-related code moves from `main` to a separate branch. By the owner's instruction of the same day the methods are behind a build-time feature flag there and are not part of the public build without a usage or licensing agreement with FoxIO. Section 12 gives the reason and what stays open. Phase 0 carries the decision out for the one such method nazr has today, JA4H, which is compiled into `main` and into the v0.1.0 image with no flag. It is a removal. It is the first phase and does not wait for an answer from FoxIO.

After Phase 0, `main` has no JA4H implementation, no directory reserved for one, no package whose purpose is to reach one, no build tag, no setting, no JA4H test vector and no example fingerprint of a FoxIO-licensed method. The flag and the code behind it are on the branch (section 22). JA4, in `internal/tlsfp`, stays, and its examples stay with it: the worked example in `tlsfp_test.go` and the JA4 values in `testdata/ipintel/ja4db.json`. FoxIO publishes JA4 under BSD 3-Clause (section 12.1).

From nazr's code as it is today, before Phase 0, with JA4H compiled into `main` and no flag:

- `internal/httpfp` holds two things. `ja4h.go` has JA4H: `JA4HFull`, `JA4HStable`, the helpers `httpVersion`, `language`, `cookiePairs` with its type `cookiePair`, `hash12`, and the constant `emptyHash`. `component.go` has the `header` component: `Component`, `parseAcceptLanguage` and the client-hints table `clientHintHeaders`. `effectiveOrder`, in `ja4h.go`, is not JA4H. It drops pseudo-headers and empty names from a captured order and falls back to the sorted keys of `r.Header`, and `Component` uses it. The package comment is in `ja4h.go`.
- `Component` returns a map with `ja4h` (set to `JA4HStable` on every request) and `order` always, `userAgent`, `accept` and `acceptEncoding` when the header is non-empty, `acceptLanguage` as `{raw, q}` when the header is non-empty, and `clientHints` when at least one client-hint header is present.
- `httpfp_test.go` has eight tests. Six test JA4H: `TestJA4HChromeLike`, `TestJA4HNoCookiesNoReferer`, `TestJA4HH2AndPadding`, `TestJA4HFallbackDeterministic`, `TestComponentJA4HIsCookieFree` and `TestJA4HStableIgnoresCookieAndReferer`. Two do not: `TestAcceptLanguageQ` and `TestClientHintsOmittedWhenAbsent`. The helper `h12` serves only the six. The helper `chromeReq` serves both groups.
- Outside the package there are two callers of JA4H. `handleThumbmark` (`internal/server/thumbmark.go`) calls `httpfp.JA4HFull(r, order)` for `events.ja4h`. `internal/server/server_test.go` calls `JA4HStable` twice and `JA4HFull` once. `serverComponents` calls `httpfp.Component(r, order)` for `/thumbmark` and, through `processWidgetReport`, for widget reports, and the same test file calls `Component` twice.
- `events.ja4h` is `text NOT NULL DEFAULT ''` (`migrations/00001_init.sql`). `store.InsertEvent` writes it from `Event.JA4H` and nothing reads it back. `store_test.go` sets the field once, in the retention test. No other table has a JA4H column. No classification rule, admin route, widget code or `siteverify` field uses JA4H. `correlation.ja4_match` compares JA4.
- Neither `stabilizationExclusionRules` in `packages/thumbmark/src/options.ts` nor `apps/api/internal/fingerprint/rules.go` names `ja4h`.
- The fixture generator `packages/thumbmark/scripts/fixtures.ts` has one sample `ja4h` string in its sample server components. It appears twice in `stringify.json`, in the input and escaped in the expected output, and six times in `filter.json`. `numbers.json` does not have it. The Go tests read inputs and expected values from those files and hold no literal that depends on it.
- `apps/demo/e2e/hash-agreement.spec.ts` does not mention `ja4h`. `preflight-stability.spec.ts` has one assertion on it and names it in a comment. Nothing else under `apps/demo` reads it. `packages/widget`, `docs/widget.md` and `docs/configuration.md` do not mention JA4H.
- `apps/api/testdata/ipintel/ja4db.json` is a fixture in the record shape of FoxIO's JA4 database. Its field names include `ja4h_fingerprint`, and one row holds a made-up JA4H-shaped string. `parseJA4DB` (`internal/ipintel/ja4db.go`) reads only `application` and `ja4_fingerprint`.
- The release workflow publishes one artefact that contains Go code: the container image, built from `apps/api/Dockerfile` with the build argument `VERSION` only. No binary is attached to a release.

### 7.2 What leaves `main`

There is no migration. Nothing is added to `main` except the tests of section 7.5 and one moved function.

| File | Change |
|---|---|
| `apps/api/internal/httpfp/ja4h.go` | Deleted. |
| `apps/api/internal/httpfp/order.go` (new) | Holds what was `effectiveOrder`, exported as `EffectiveOrder(r *http.Request, headerOrder []string) []string` with its behaviour unchanged, and the package comment, which now reads "Package httpfp computes the `header` fingerprint component." |
| `apps/api/internal/httpfp/component.go` | `Component` no longer sets `ja4h` and calls `EffectiveOrder`. The last sentence of its comment, which describes the `ja4h` value, is removed. |
| `apps/api/internal/httpfp/httpfp_test.go` | The six JA4H tests and `h12` are deleted, with the imports only they used. `TestAcceptLanguageQ`, `TestClientHintsOmittedWhenAbsent` and `chromeReq` stay. Section 7.5 lists the two new tests. |
| `apps/api/internal/server/thumbmark.go` | In `handleThumbmark` the `JA4H:` field of the `store.Event` literal and the two comment lines above it are removed. `serverComponents` is unchanged and still calls `httpfp.Component`. |
| `apps/api/internal/store/events.go` | `Event` loses the field `JA4H`. `InsertEvent` loses the `ja4h` column and its argument, and its placeholders are renumbered from 21 to 20. The column default then writes the empty string. |
| `apps/api/internal/store/store_test.go` | The `JA4H: "jh"` value in the retention test is removed. |
| `apps/api/internal/server/server_test.go` | Section 7.5. |
| `packages/thumbmark/scripts/fixtures.ts`, `apps/api/testdata/fixtures/stringify.json`, `filter.json` | Section 7.4. |
| `apps/api/testdata/ipintel/ja4db.json` | The made-up `ja4h_fingerprint` string in the row that has no JA4 becomes `null`. The row is skipped for its null `ja4_fingerprint` either way, so no test changes. The field names stay, because they are the database's record shape and the JA4 lookup that reads it stays (section 11). |
| `apps/demo/e2e/preflight-stability.spec.ts` | The `ja4h` assertion is removed, and the comment at the top names `header.order` only. The `header.order` assertions beside it cover the regression. |
| Documentation and `CLAUDE.md` | Section 7.6. |

`EffectiveOrder` is exported because it costs nothing and is the one point the flagged code on the branch needs from `httpfp`. `main` keeps no other seam: no interface, no hook, no optional field.

Files that do not change in Phase 0: every migration, `apps/api/package.json`, `apps/api/Dockerfile`, `.github/workflows/ci.yml`, `.github/workflows/release.yml`, `deploy/compose/smoke.sh` and `deploy/compose/.env.example`. `main` has one build variant, so CI, `pnpm test`, `pnpm lint`, the smoke pass, the e2e suites and the release build exactly what they build today.

### 7.3 The `header` component and `events.ja4h` after the removal

| | After Phase 0 |
|---|---|
| `header.ja4h` | No key. |
| `header.order` | Always present. A list of lowercase names. |
| `header.userAgent`, `header.accept`, `header.acceptEncoding` | Present when the request header is non-empty. |
| `header.acceptLanguage` | `{raw, q}` when the request header is non-empty. |
| `header.clientHints` | A map of the client-hint headers present, omitted when there is none. |
| `events.ja4h` | The column stays. New rows hold the empty string. Rows written before the upgrade keep their value. |

The key is absent and not an empty string, because an empty string would be stringified and hashed. The column stays because dropping it is a migration nobody needs yet. No code on `main` reads or writes it by name after Phase 0.

**Every thumbmark changes once.** After Phase 0 the server hashes a `header` component without `ja4h`, so no thumbmark it computes equals one computed by v0.1.0 for the same browser. `visitor.Resolver.Resolve` reuses a visitor when the body carries a known `visitorId`, so a browser that still holds its id keeps its visitor and gains a second thumbmark row. Every other browser becomes a new visitor, and `uniqueness` restarts. No deployment is known to hold production data, which makes this the cheapest moment for the change. No public build reproduces the thumbmarks of v0.1.0.

**What leaves the hash.** JA4H part a is the method, the HTTP version, the two flags (forced to `nn` in the stable form), the header count and the first four characters of the primary language. Part b is a hash of the header names in order. The names and their order stay in the hash as `header.order`, and the count follows from them. The method is `POST` on both routes that hash. What leaves is the HTTP version and, in one case, the language: `header.acceptLanguage` stays hashed for most browsers, and the `private` stabilization rule, where it applies, excludes it for Chrome and Edge. For those browsers JA4H was the only server field that carried the primary language. The client's `locales` component still carries the browser's languages. Events also lose the cookie-name and cookie-value hashes of parts c and d.

### 7.4 Fixtures

The sample `ja4h` line is removed from `serverComponents.header` in `packages/thumbmark/scripts/fixtures.ts`. `pnpm --filter @nazr/thumbmark fixtures` is run and the regenerated `stringify.json` and `filter.json` are committed in the same change. No Go test changes for this, because the tests take their expected values from the files. The value was an opaque string to the stringify and filter code, so nothing about those functions is covered less.

### 7.5 Tests

| File | Change |
|---|---|
| `apps/api/internal/httpfp/httpfp_test.go` | New `TestEffectiveOrder`: pseudo-headers and empty names are dropped from a captured order, the names keep their case and order, and a nil order gives the sorted keys of `r.Header`, the same on two calls. It replaces what `TestJA4HH2AndPadding` and `TestJA4HFallbackDeterministic` covered of that function. New `TestComponentKeys`: for a request with every optional header set, the key set of `Component` is exactly `order`, `userAgent`, `accept`, `acceptEncoding`, `acceptLanguage`, `clientHints`. |
| `apps/api/internal/server/server_test.go` | In the first thumbmark test the assertion that `components.header.ja4h` equals `httpfp.JA4HStable` becomes an assertion that `components.header` has no `ja4h` key, and the block that compares `ev.JA4H` with `httpfp.JA4HFull` is removed with the field. In `TestServerComponentsStringifiable` the expected key list loses `ja4h`, the `JA4HStable` assertion is removed, and the comment above the list no longer names it. The two `httpfp.Component` calls that build the expected server components stay. |
| `apps/api/internal/store/store_test.go` | Section 7.2. No new store test: the insert is already exercised, and it fails if the statement and its arguments disagree. |

`hash-agreement.spec.ts` needs no change. The client hashes its own components merged with the server components from the response, and the server hashes the components it returns, so the two agree whether or not `ja4h` is among them.

Phase 0 is done when `pnpm lint`, `pnpm typecheck`, `pnpm test` with `NAZR_TEST_REQUIRE_DB=1` for the Go tests, the fixture drift check, the demo e2e suite and `pnpm smoke:compose` pass, and the search below finds only what it should. The demo e2e suite is run after `pnpm --filter @nazr/api build`, because it builds `apps/api/bin/nazr` only when the binary is missing and would pass against a binary that still computes JA4H. The search is case-insensitive for `ja4h`, over tracked files outside `docs/superpowers` and `packages/jb`, with matches of `ja4header` (the identifier `JA4Header`, which stays) set aside. It finds only the column in `migrations/00001_init.sql`, the field name `ja4h_fingerprint` on each row of `testdata/ipintel/ja4db.json` and the sentences section 7.6 writes.

### 7.6 Documentation, `CLAUDE.md` and the release

These edits land with the removal and not before it. The documents are not edited now, because JA4H is still compiled into `main` today and they describe that code truthfully. From the Phase 0 commit on, every mention of a FoxIO-licensed method in a document on `main` says what the rule at the top of this document says. The sentence to use, with the method named, is: "JA4H is a FoxIO-licensed method. It is behind a build-time feature flag and is not part of the public build without a usage or licensing agreement with FoxIO." A mention that only describes a method in the world (what FoxIO's licence says, what an edge or a firewall computes) needs no such sentence. A sentence that goes on to nazr having, computing, storing, planning or enabling the method does. The table names each file, the mentions it has today and what they must then say.

| File | Change |
|---|---|
| `README.md` | The "HTTP headers" row of the signal status table, which reads "JA4H (cookie-free in the fingerprint), header order" today, reads "header order". In the "Deferred" row "JA4T/TCP" becomes "TCP capture", so the row names no FoxIO-licensed method, and the rest of the row stays. The Licensing section gains a paragraph that says: nazr implements JA4, which FoxIO publishes under BSD 3-Clause; every other JA4+ method, JA4H and JA4T among them, is under the FoxIO License 1.1; in nazr those methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO; the `main` branch, every release after v0.1.0 and the published image contain none of them; v0.1.0 computed JA4H with no flag, and its source remains in the git history and in the v0.1.0 tag. |
| `docs/protocol.md` | The response example loses its `ja4h` line. The `components.header.ja4h` bullet is removed. The two mode notes that name `ja4h` speak of `header.order` only. The "Deviations from the design spec" list gains one line, which is then the only place the file names JA4H: "JA4H is a FoxIO-licensed method. It is behind a build-time feature flag and is not part of the public build without a usage or licensing agreement with FoxIO. The public build does not compute it, `components.header` has no `ja4h`, and `events.ja4h` is an unused column." The file names no other FoxIO-licensed method. |
| `docs/signals.md` | The `header` row of the server components table loses `ja4h`. The paragraph under the table that describes `header.ja4h` is removed. The header-order paragraph says that for HTTP/1.1 over TLS `header.order` falls back to sorted names, and no longer names `ja4h`. The "Deviations from the design spec" list gains the same line as `docs/protocol.md`, which is then the only place the file names JA4H. Its mentions of FoxIO's JA4 database concern JA4 and stay. The file does not name JA4T today, and Phase 0 adds no mention of it. |
| `docs/widget.md` | No edit. The file names no FoxIO-licensed method today (searched at `7630a75`), and Phase 0 adds none. `correlation.ja4_match` concerns JA4. Any later edit that names JA4H, JA4T or another FoxIO-licensed method uses the sentence above. |
| `docs/configuration.md` | No edit. The file names no FoxIO-licensed method today: its FoxIO mentions are the JA4 database settings, which concern JA4. It lists no flag setting, because `NAZR_JA4PLUS` and the other settings of flagged work are not on `main`. Any later edit that names JA4H, JA4T or another FoxIO-licensed method uses the sentence above. |
| `CLAUDE.md` | The architecture paragraph lists the `header` component as "header order, Accept-Language", in place of "stable cookie-free JA4H, header order, Accept-Language". In "Deliberate stability choices" the entry "The stable JA4H drops cookies" is replaced by the entry quoted under this table. The file does not name JA4T today, and the new entry is the only place it then does. |
| `docs/superpowers/specs/2026-10-21-nazr-design.md` | An amendment note under the title, not a rewrite. The note says that JA4H and JA4T are FoxIO-licensed methods, that in nazr they are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO, and that the passages it lists are to be read with that. For JA4T it lists section 2 and section 18, where JA4T is a non-goal and deferred. For JA4H it lists the `httpfp` row of section 3.1, the proxied-mode bullet of section 5 ("JA4H computed locally"), section 5.3 (the JA4H definition and `ja4h` in the `header` component), the `ja4h` column of `events` in section 11 and the JA4H vectors of section 17. It says of those passages that JA4H was built into `main`, that Phase 0 of this document removed it, that the `header` component has no `ja4h`, that `events.ja4h` is unused, and that the JA4H vectors are no longer wanted on `main`. That spec's mentions of FoxIO's JA4 database and of FoxIO's published JA4 examples concern JA4 and need no note. |
| `docs/superpowers/plans/2026-10-22-02-go-api.md` | A dated note under the title. The body is left as written, because a plan is a record of what was built at the time. The note says that this plan built JA4H into `main` (its goal line, Task 6, the `JA4H` field of `Event` in Task 9 and the `components.header.ja4h` assertion in Task 13), that Phase 0 of this document removed it, that JA4H is a FoxIO-licensed method, behind a build-time feature flag and not part of the public build without a usage or licensing agreement with FoxIO, and that the JA4H steps of the plan are not run again on `main`. |
| The other plans and specs under `docs/superpowers/` | No change. None names a FoxIO-licensed method (searched at `7630a75`). |

The `CLAUDE.md` entry:

> **FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build.** Every JA4+ method except JA4 (JA4H, JA4T and the rest) is under the FoxIO License 1.1. In nazr these methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO. The flag and the code behind it are not on `main`: they belong to the unpublished branch `ja4plus`. JA4H was removed from `main`: the `header` component has no `ja4h`, and `events.ja4h` is an unused column that new rows leave empty. Do not add JA4H, JA4T or any other JA4+ method except JA4 to `main`, and do not add a build tag, a setting, a stub or test vectors for one. A document on `main` that names one of these methods says the same in these words (`docs/superpowers/specs/2026-12-25-ja4plus-architecture-design.md`, sections 7.6 and 22).

Release: Phase 0 ships in the first release after v0.1.0. Its note says that every thumbmark changes, that `components.header.ja4h` is gone and `events.ja4h` is empty in new rows, and that the public build no longer implements any JA4+ method except JA4: the other methods are FoxIO-licensed, are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO. The stock client and the fork need no release.

The v0.1.0 image is removed from the registry once that release is published, so that there is always a published image (decided by the owner, section 19.1). The release workflow also tagged the v0.1.0 image `latest`, and the new release moves that tag. The release was built for `linux/amd64` and `linux/arm64` (`.github/workflows/release.yml`), so the registry holds a tagged index, one untagged version per platform and possibly attestation versions. The owner deletes every package version that belongs to v0.1.0 and confirms that a pull by digest fails for each platform. What the registry does with the untagged versions when only the tagged index is deleted is unverified. The v0.1.0 git tag and its source archive are not touched.

### 7.7 Creating the branch

These steps are described here and were not run.

1. Before the first Phase 0 commit, the branch `ja4plus` is created at `main`'s head: `git branch ja4plus` in a checkout of `main`. It then holds the code as it was, JA4H included and with no flag, exactly as `main`'s public history has it. Nothing is built from the branch in that state: its first work puts JA4H behind the flag. That commit is the **base**: the parent of the first Phase 0 commit, `<first Phase 0 commit>^`. Its hash is written into the message of the first Phase 0 commit. The base is a commit of `main`'s own history, and that history is what keeps the removed code. The branch is a working line and not the store: once it merges `main` it no longer points at the base.
2. No upstream is set for it, and it is not pushed to the public remote. A branch pushed there is as public as `main`, and flagged code is not published without an agreement with FoxIO. Whether the branch may be pushed to a private remote is the owner's decision (section 19.2 decision 11). Until then it exists only in the owner's local repository, and a second copy is the owner's to arrange.
3. Phase 0 is then committed to `main` as section 7.2 lists.
4. Nothing more happens on the branch until there is a usage or licensing agreement with FoxIO. The design for the flagged work that would follow is not part of this document (section 22).

At creation the branch holds nothing that is not already public: its head is a commit of `main`'s own history. Keeping it unpublished matters from the first commit of new FoxIO-method work.

What moving the code to a branch does not do: the JA4H source, written before any flag existed, remains in the public history of `main`, in the v0.1.0 tag and in that tag's source archive. Rewriting public history is not proposed. This is a fact to tell FoxIO (section 12.5) and not a problem this design solves.

## 8. Phase A: proxied mode that can be trusted behind a CDN

### 8.1 Facts the design rests on

From nazr's code:

- `proxiedJA4` (`thumbmark.go`) returns the trimmed value of `NAZR_JA4_HEADER` whenever the mode is `proxied`. There is no format check and no peer check. The value becomes `tls = {"ja4": v}` and is hashed.
- `ClientIP` (`clientip.go`) walks `NAZR_CLIENT_IP_HEADER` from the right, skipping entries inside `NAZR_TRUSTED_PROXIES`. The connection's peer is never tested against that list.
- In proxied mode the HTTP/1.1 sniffer (`internal/conn/h1sniff.go`, `parseHeaderOrder`) records every header name in the proxy's request, lowercased. Nothing removes proxy-added names. `httpfp.Component` puts that list in `header.order`.
- The sniffer stops for the rest of a connection after a request with any `Transfer-Encoding` or `Upgrade` header, a `CONNECT`, conflicting or invalid `Content-Length` values, a head that is not a request, or a head over the size limit `maxH1Head` (`parseHead` and `feedH1` in `h1sniff.go`). Later requests on that connection get the sorted-names fallback in `httpfp.EffectiveOrder` (`effectiveOrder` before Phase 0), which uses the keys of `r.Header` in Go's canonical case.
- Proxied mode is exercised by three tests in `internal/server/server_test.go`: `TestProxiedModeReadsJA4Header`, `TestClientIPProxiedRightmostUntrusted` and `TestServerComponentsStringifiable`. The third calls `serverComponents` directly with the JA4 header value `t13d_x`, which section 8.4 drops, so it changes with this design. `internal/certs/certs_test.go` also loops over the mode. No Compose file, smoke pass or e2e spec runs proxied mode.

About CloudFront and the application load balancer:

| Fact | Status |
|---|---|
| An origin request policy can add `CloudFront-Viewer-JA4-Fingerprint`, `CloudFront-Viewer-JA3-Fingerprint`, `CloudFront-Viewer-Header-Order`, `CloudFront-Viewer-Header-Count`, `CloudFront-Viewer-Http-Version`, `CloudFront-Viewer-Address`, `CloudFront-Viewer-TLS`, `CloudFront-Viewer-TLS-Details`, country and ASN. | Verified (CloudFront developer guide, "Add CloudFront request headers"). |
| The JA3, JA4, header-order, header-count and TLS-details headers are not in the managed policy `AllViewerAndCloudFrontHeaders-2022-06`. They need a custom policy. A policy holds 10 headers by default. | Verified (managed policies page, quotas page). |
| An origin request policy with header behaviour `allViewerAndWhitelistCloudFront` forwards every viewer header and adds the listed CloudFront headers. With `whitelist`, only the listed headers reach the origin. | Verified (CloudFront API reference, `OriginRequestPolicyHeadersConfig`, read 2026-12-25). |
| The JA3 and JA4 headers are present only for HTTPS viewer requests. | Verified (same page as the first row). |
| CloudFront can add a custom header to origin requests, and it overwrites the value of a viewer-sent header of the same name. The name cannot begin with `X-Amz-` or `X-Edge-`. | Verified (CloudFront developer guide, "Add custom headers to origin requests", read 2026-12-25). |
| The CloudFront guide presents a `CloudFront-Viewer-Header-Count` that does not match the number of names in `CloudFront-Viewer-Header-Order` as a reason to deny a request. | Verified (same page as the first row). It does not say when the two differ for an honest viewer (tests T6, T8). |
| The edge's web firewall can block a viewer request by the presence of a header name. | Unverified. It was not checked. Section 14 relies on it only as an interim measure. |
| `CloudFront-Viewer-Header-Order` is the viewer's header names in the order sent, separated by colons, truncated beyond 7,680 characters. | Verified. |
| `CloudFront-Viewer-Address` is `ip:port`. | Verified for IPv4 (documented example `198.51.100.10:46532`). The IPv6 form is unverified (test T9). |
| `CloudFront-Viewer-TLS` is `version:cipher:handshake`, where handshake is `fullHandshake`, `sessionResumed` or `connectionReused`. The cipher is the negotiated one, not the offered list. | Verified. |
| The JA3 value is a 32-character MD5 hex string. | Verified (AWS WAF documentation and prescriptive guidance). |
| The JA4 value's format is not given on the CloudFront page. AWS WAF documentation describes JA4 as 36 characters, which matches FoxIO's `a_b_c` form. The October 2024 launch post says 38 characters, which does not. | Unverified that the string equals nazr's own JA4 for the same ClientHello (test T11). |
| No documented field gives an origin the TLS extension list, the offered cipher list, an HTTP/2 fingerprint or anything TCP. This holds for origin headers, CloudFront Functions, Lambda@Edge, connection functions and every log type. | Verified by absence from the documented field lists. No page states the negative. |
| CloudFront overwrites or drops a viewer-supplied `CloudFront-Viewer-*` header. | Unverified. No AWS source states it (test T1). |
| The JA3 and JA4 headers are present for HTTP/3 viewers, and the JA4 then starts with `q`. | Unverified (tests T2, T3). The only related AWS statement concerns Envoy-based load balancing, where HTTP/3 requests have no JA3 or JA4. |
| The exact value strings of `CloudFront-Viewer-Http-Version`. | Unverified. It was not checked. |
| The case of names in `CloudFront-Viewer-Header-Order` for HTTP/2 and HTTP/3 viewers, and whether pseudo-headers appear. | Unverified (test T5). The documented example is mixed case. |
| Whether `CloudFront-Viewer-Header-Order` includes Cookie and Referer. | Unverified (test T6). |
| An application load balancer gives targets no TLS fingerprint. It can add only the negotiated TLS version and cipher (`x-amzn-tls-version`, `x-amzn-tls-cipher-suite`) and the `X-Amzn-Mtls-Clientcert-*` headers. | Verified (ALB header modification page). |
| An application load balancer lowercases header names for HTTP/2 front-end connections, restoring mixed case for seven names. | Verified. |
| Whether an application load balancer preserves header order to targets. | Unverified (test T7). |
| CloudFront always opens its own connection to the origin, so a target never sees the viewer's ClientHello. | Inferred. No single sentence in the documentation says CloudFront always terminates viewer TLS. |

Two assumptions stand in for facts that no source gives. The design is safe whether or not either holds, and each names the test that establishes it.

- **The header order of CloudFront's request to the origin is assumed not to be the viewer's order.** T18 establishes it. Section 8.5 therefore takes the order only from the edge's report and never from the sniffed request when a report is configured.
- **The edge JA4 is assumed not to be one value per client.** T10 establishes it. Section 8.6 therefore keeps the edge JA4 out of the hash under the `cloudfront` preset.

### 8.2 Edge trust

A request in proxied mode is **edge-trusted** when both of the following hold.

- (a) `NAZR_TRUSTED_PROXIES` is empty, or the connection's socket peer is inside it. The socket peer is the holder's `PeerAddr` when valid, else `r.RemoteAddr` parsed as `ClientIP` parses it today. When neither gives an address and the list is non-empty, the request is not edge-trusted.
- (b) `NAZR_PROXY_SECRET` is empty, or the request carries exactly one value of the header named by `NAZR_PROXY_SECRET_HEADER` and that value equals one of the configured secrets.

The comparison in (b) is constant-time. The builder hashes the presented value and each configured value with SHA-256 and compares the digests with `subtle.ConstantTimeCompare`, evaluating every configured value without an early exit, so neither the length nor the matching position leaks.

The socket peer is the TCP peer of the accepted connection. It is not the PROXY protocol v2 source address, because a PROXY header is itself a claim by the peer. `conn.Holder` gains the field `PeerAddr` for it (section 8.11). The parsed peer list sits behind one field of the edge type in `edge.go`, so that moving it to a variable of its own (section 19.2 decision 6) would be a configuration change only.

On a request that is **not** edge-trusted nazr does the following.

- It ignores every edge-supplied header: the JA4, JA3, header-order, header-count, client-address and edge-TLS headers, and `NAZR_CLIENT_IP_HEADER`.
- It uses the socket peer as the client. A PROXY protocol address is not used for it, for the reason given above.
- It serves the request. It does not answer 403. A target-group health check to `/healthz`, a private service calling `/widget/v1/siteverify` and an operator calling `/admin/*` all arrive without the secret and must work. `/thumbmark` and `/beacon` are served as well, and their rows are filtered by the flag below.
- It never gives the request a widget verdict better than `inconclusive` (decided by the owner, section 19.1 decision 5). In `processWidgetReport` a report that would be `pass` is stored and answered as `inconclusive`, no token is signed, and no interactive offer is attached, because the `interactive` verdict earns a token. In `processInteract` an untrusted request takes the handler's existing failure path: the verdict is `interactive_failed` and no token is signed. `Store.UpgradeWidgetReport` also refuses a report whose `edge_trusted` is false, by one more condition in its `WHERE` clause. The verdicts `pow_failed` and `invalid` are unchanged. Section 14 gives the reason.
- It records `edge_trusted = false` on any event or widget report the request creates, so analysis can exclude the row.

The secret header and its value never reach a log line, a stored component or `header.order`. Three measures enforce that. The edge middleware deletes the header from `r.Header` after evaluating it, whatever the result. The header's name is always removed from the header order (section 8.5). `Config.Validate` rejects a `NAZR_PROXY_SECRET_HEADER` that names a header nazr reads for another purpose: `user-agent`, `accept`, `accept-encoding`, `accept-language`, any `sec-ch-ua*` name, `cookie`, `referer`, `host`, `origin`, `content-type`, `content-length`, `x-api-key`, `authorization`, and each configured edge input header. Under the `cloudfront` preset it also rejects a name that begins with `x-amz-` or `x-edge-`, which CloudFront cannot add (verified, section 8.1). nazr has no access log and no log statement that prints request headers today, and the implementation must not add one.

With neither `NAZR_TRUSTED_PROXIES` nor `NAZR_PROXY_SECRET` configured, no check applies and every request in proxied mode is treated as it is today. `edge_trusted` is then NULL. `serve` logs one warning at start when the mode is `proxied` and neither is set: "proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES".

Rule (a) changes behaviour for one existing configuration, and section 17 item 3 states it: a deployment that already sets `NAZR_TRUSTED_PROXIES` for the client-IP walk and whose immediate peer is not in the list.

New settings:

| Variable | Type | Default | Secret | Effect |
|---|---|---|---|---|
| `NAZR_PROXY_SECRET_HEADER` | string | empty | no | Name of the request header that carries the edge secret. Must be set when `NAZR_PROXY_SECRET` is set and must be empty when it is not, else validation fails. Compared case-insensitively. |
| `NAZR_PROXY_SECRET` | list of one or two strings, comma-separated | empty | yes | The accepted secret values. Two values exist so a rotation has an old and a new value valid at once. Each value must be at least 16 characters. More than two values fail validation. A secret must not contain a comma: the list is split on commas before `Validate` runs, so validation cannot detect one, and `docs/configuration.md` says so. Redacted by `Config.Redacted`. |

Changed setting:

| Variable | Change |
|---|---|
| `NAZR_TRUSTED_PROXIES` | Keeps its role in the client-IP walk. When non-empty in proxied mode it is also the list the socket peer must be inside for a request to be edge-trusted. |

Metric: a new counter `nazr_edge_requests_total{trusted}` with label values `true`, `false` and `unchecked`, incremented once per request in proxied mode. It carries no address. Health checks, `siteverify` callers and admin calls arrive without the secret by design, so `trusted="false"` is never zero. An operator detects a failing upgrade or rotation by a drop in the `trusted="true"` rate, or by reading the counter beside the per-route `nazr_requests_total`.

### 8.3 Edge inputs and presets

Each edge input is honoured only in proxied mode and only on an edge-trusted request. A setting whose value is `off` (case-insensitive) disables that input, because an empty value cannot override a default or a preset.

| Variable | New | Default | Secret | Effect on an edge-trusted request |
|---|---|---|---|---|
| `NAZR_JA4_HEADER` | no | `x-ja4` | no | Header holding the JA4 the edge computed. Used for classification, `events.ja4`, the `/beacon` observation and, when `NAZR_PROXY_HASH_TLS` is true, the `tls` component. |
| `NAZR_JA3_HEADER` | yes | empty | no | Header holding the edge's JA3 hash. Stored in the existing column `events.ja3_hash`. Never a component. |
| `NAZR_HEADER_ORDER_HEADER` | yes | empty | no | Header holding the viewer's header names in order, colon-separated. Source of `header.order` (section 8.5). |
| `NAZR_HEADER_COUNT_HEADER` | yes | empty | no | Header holding the viewer's header count as a decimal integer. Used only to detect a truncated order value. Ignored when no order header is in effect, so that switching the order header `off` under a preset does not fail start-up. |
| `NAZR_CLIENT_ADDR_HEADER` | yes | empty | no | Header holding the viewer's `ip:port`. When present and valid it supplies the client address, in preference to walking `NAZR_CLIENT_IP_HEADER`, and the client port (section 8.10). |
| `NAZR_EDGE_TLS_HEADER` | yes | empty | no | Header holding the edge's description of the viewer's TLS session. Stored verbatim in the new column `events.edge_tls`. Never a component. It is what lets test T10 be read from stored events. |
| `NAZR_PROXY_STRIP_HEADERS` | yes | empty | no | List of header names, matched case-insensitively, removed from the sniffed order and from the sorted fallback (section 8.5). An entry ending in `*` is a prefix match. It is never applied to an edge-reported order. It applies in proxied mode to trusted and untrusted requests alike. |
| `NAZR_PROXY_HASH_TLS` | yes | `true` | no | Whether the edge JA4 is placed in the `tls` component and so in the hash (section 8.6). |
| `NAZR_PROXY_PRESET` | yes | empty | no | Empty or the name of a preset. `cloudfront` is the only one that ships. Any other value fails validation. A preset supplies values for the variables in this table that are absent or empty. |

**Presets are a general mechanism.** A preset is a named table of values for the variables above and nothing else. Each preset is one entry in `apps/api/internal/config/preset.go`. Adding one takes that entry, its table in `docs/configuration.md` and a case in the preset test of section 15.2. A deployment behind an edge that has no preset sets the individual variables by hand. `cloudfront` is the only preset that ships, because CloudFront is the only edge that was checked against documentation. Cloudflare, Fastly, Akamai, and self-run HAProxy and nginx are candidates and were not checked. That each can supply a JA4 and a client address in some form rests on the author's memory, which is not a source. Before one of them ships as a preset it needs its own check of the header names, the value formats, whether it reports the viewer's header order, and whether it keeps that order to the origin.

The `cloudfront` preset supplies:

| Variable | Preset value |
|---|---|
| `NAZR_JA4_HEADER` | `CloudFront-Viewer-JA4-Fingerprint` |
| `NAZR_JA3_HEADER` | `CloudFront-Viewer-JA3-Fingerprint` |
| `NAZR_HEADER_ORDER_HEADER` | `CloudFront-Viewer-Header-Order` |
| `NAZR_HEADER_COUNT_HEADER` | `CloudFront-Viewer-Header-Count` |
| `NAZR_CLIENT_ADDR_HEADER` | `CloudFront-Viewer-Address` |
| `NAZR_EDGE_TLS_HEADER` | `CloudFront-Viewer-TLS` |
| `NAZR_PROXY_STRIP_HEADERS` | `x-forwarded-*`, `x-amzn-*`, `x-amz-cf-id`, `via`, `cloudfront-*`, plus the name of each configured edge input header |
| `NAZR_PROXY_HASH_TLS` | `false` |

The six header names are the six a custom origin request policy must add. They fit the default quota of ten (verified) only when the policy's header behaviour is `allViewerAndWhitelistCloudFront`, because under `whitelist` the viewer headers nazr reads would share the same list of ten. The strip list covers the names CloudFront and an application load balancer add. The `x-forwarded-*` family, `x-amzn-trace-id`, `x-amzn-tls-*` and `x-amzn-mtls-*` are verified for the load balancer, and the prefix `x-amzn-*` covers them. That CloudFront adds `x-amz-cf-id` and `via` to an origin request is unverified here, and the builder confirms both names against CloudFront's request-header documentation. The complete set of names CloudFront adds is unverified as well, and the `cloudfront-*` prefix is there so that the list does not need to be complete.

Precedence: a variable set to a non-empty value overrides the preset. A variable that is absent or empty takes the preset value. Empty must count as absent because `serve` passes `os.LookupEnv`, which reports a variable set to the empty string as present, and Compose files produce that shape (`${VAR:-}`). The preset is applied inside `config.Load` after the env parse, and only when the mode is `proxied`. `--print-config` therefore prints the effective values: the preset's in proxied mode, and none of them in any other mode, where `serve` logs at start that `NAZR_PROXY_PRESET` is ignored. An explicit `NAZR_PROXY_STRIP_HEADERS` replaces the preset's list and does not extend it, like every other variable, and `docs/configuration.md` prints the preset's list in full so that an operator can copy it and add to it.

The secret header's name is always in the effective strip set when `NAZR_PROXY_SECRET_HEADER` is set, with or without a preset. So are the names in `NAZR_HEADER_ORDER_HEADER` and `NAZR_HEADER_COUNT_HEADER` when they are set: neither has a default, so no existing deployment changes, and the sorted fallback of step 4 then does not depend on whether the report arrived. Without a preset the names of the other edge input headers are **not** added implicitly, because `NAZR_JA4_HEADER` has the default `x-ja4`, and removing it from the order implicitly would change the thumbmark of every existing proxied deployment. An operator without a preset lists them in `NAZR_PROXY_STRIP_HEADERS`.

### 8.4 Validation

A value that fails validation is treated as absent and counted in `nazr_fingerprint_parse_errors_total{kind}`. The metric's help text ("tls, h2") is extended with the new kinds.

| Input | Accepted form | On failure | `kind` |
|---|---|---|---|
| JA4 | After trimming and lowercasing: `^[tqd][0-9a-z]{2}[di][0-9]{4}[0-9a-z]{2}_[0-9a-f]{12}_[0-9a-f]{12}$`. That is the 36-character FoxIO form: a ten-character part a, and two 12-hex parts (verified, FoxIO JA4 specification). | Dropped. No `tls` component, `events.ja4` empty, `hasTLS` false. | `edge_ja4` |
| JA3 | After trimming and lowercasing: 32 hex characters. | Dropped. `events.ja3_hash` NULL. | `edge_ja3` |
| Header order | Section 8.5. | Sorted-names fallback. | `edge_order` |
| Client address | An address and a decimal port from 1 to 65535. Accepted spellings: `ip:port`, `[ipv6]:port`, and an unbracketed IPv6 address followed by `:port`, split at the last colon. The existing `parseHostAddr` must not be used for this header, because it would parse an unbracketed `ipv6:port` as an IPv6 address with the port as its last group. | The connection address is used and the client port is NULL. The client-IP header is not consulted, which matches today's rule that an unparseable entry returns the peer. | `edge_addr` |
| Edge TLS | At most 128 bytes of printable ASCII. | Dropped. | `edge_tls` |

The JA4 check applies to every proxied deployment, including one that sets no new variable. A proxy that sends something other than a FoxIO-form JA4 in `x-ja4` loses its `tls` component on upgrade. That is listed in section 17.

### 8.5 Header order behind an edge

The edge middleware computes one **effective header order** per request. It goes to `httpfp.Component` in place of the sniffed order, through an explicit input that separates "no order known" from "use exactly this order", because `EffectiveOrder` treats every zero-length order as "no capture" and would put all keys of `r.Header` back, edge-added names included.

**When a trusted header-order value is available.** The request is edge-trusted, `NAZR_HEADER_ORDER_HEADER` is configured and the header is present.

1. Split the value on `:`. Trim each token. Drop empty tokens. Lowercase each name. nazr lowercases because its own captures are lowercase (HTTP/2 names are lowercase on the wire, and `parseHeaderOrder` lowercases HTTP/1.1 names), and because the case CloudFront reports is unverified (T5). Lowercasing makes the result independent of that answer.
2. The value is treated as truncated when its length is 7,680 characters or more, or when `NAZR_HEADER_COUNT_HEADER` is in effect and its value is missing, is not a decimal integer, or differs from the number of names from step 1. The comparison uses the list as reported, before anything is removed from it.
3. When the value is not truncated and holds at least one name, it is the effective order, used as reported, Cookie and Referer included when the edge lists them. The strip set is not applied to it, because it lists what the viewer sent and not what the edge added. The one exception is the secret header's name, which is removed after the comparison of step 2, because that name must never reach `header.order` (section 8.2). `header.order` is the resulting list. A custom origin header, the origin secret among them, is added to the origin request and was never sent by the viewer, so it should not appear in the reported order (inferred). nazr therefore does not need to read the distribution's configuration. Whether a viewer-request function that edits request headers changes the report is unverified (T17).
4. When the value is truncated or empty, the effective order is the **sorted fallback**: the keys of `r.Header` in Go's canonical case, minus the effective strip set, sorted. That is today's fallback in `EffectiveOrder` with the strip set applied, so with an empty strip set it is today's value byte for byte, and setting only the edge secret changes no thumbmark (the middleware has already deleted the secret header from `r.Header`). It exists so that a truncated list never produces an order that varies with where the cut fell. The request is counted under `edge_order`.

A trusted request on which a configured order header is absent takes step 4 as well, and so does a request that is not edge-trusted while an order header is configured. One fallback for every "configured but unusable" case keeps a browser's thumbmark from depending on which failure occurred. It also keeps a failed secret rotation from giving every request the sniffed order of an edge that is assumed not to preserve order.

Whether CloudFront's count and its order list count the same things (repeated header fields, pseudo-headers, Cookie and Referer) is unverified (T5, T6, T8). If they differ systematically, every affected request takes the fallback. A new counter `nazr_edge_header_order_total{source}` with values `edge`, `fallback` and `sniffed` makes that visible in the first hour of a deployment. The CloudFront guide treats a mismatch as a viewer anomaly (section 8.1), so a client may be able to force the fallback at will. Phase A counts a mismatch and does not record it on the event.

**When no order header is configured.** `NAZR_HEADER_ORDER_HEADER` is not set. This applies to trusted and untrusted requests alike.

- The effective order is the order `conn.Holder.OrderFor` returned, with every name in the effective strip set removed.
- When `OrderFor` returned nil, the effective order is the sorted fallback of step 4. With an empty strip set that is today's fallback unchanged, which keeps a deployment that sets nothing new byte-for-byte identical.
- When stripping leaves no name, the effective order is an explicit empty order and not "no capture": `header.order` is an empty list.

Stripping yields a stable order only behind a proxy that keeps the viewer's header order. The design assumes that CloudFront's request to the origin does not keep it, until T18 shows otherwise. Under that assumption the sniffed order behind CloudFront is noise with or without the strip list, and a deployment there must configure the order header, as the preset does. This limits the decision to strip the sniffed order: it serves order-preserving proxies and requests that reach nazr directly. A sniffed order is also lost for the rest of a connection after any of the stop conditions in section 8.1, and those requests add to the `fallback` share of the counter.

`headerOrder` in `internal/server/server.go` keeps calling `OrderFor` on every request in every case, because the call is also what consumes the queued capture.

**What does not change.** The `userAgent`, `accept`, `acceptEncoding`, `acceptLanguage` and `clientHints` fields of the `header` component still come from `r.Header`. They are the browser's values only if the edge forwards them unmodified, which is an operator requirement stated in the deployment guide and checked by test T12. The same requirement covers the viewer headers the handlers need for other purposes: `x-api-key` (authentication), `Origin` (key origin scoping and CORS), `Referer` (the widget frame derives the embedding origin from it), `Content-Type` and `Host` (the widget token issuer is `https://<Host>` unless `NAZR_WIDGET_ISSUER` is set). The edge must also pass the `OPTIONS` preflights, which nazr answers itself.

### 8.6 JA4 and the thumbmark hash behind an edge that resumes sessions

nazr disables session tickets in terminate mode because a resumed TLS 1.3 handshake adds the `pre_shared_key` extension to the ClientHello, which changes JA4's extension count and extension hash (`docs/protocol.md`, connection modes). An edge resumes sessions and CloudFront reports it in `CloudFront-Viewer-TLS` (verified). What follows for the edge JA4 is inferred from how JA4 is computed, and no source states it.

- TLS 1.3: a ClientHello that offers a ticket carries `pre_shared_key`, so its JA4 differs from the same browser's JA4 without one. The extension is present whenever the client offers a ticket, including when the edge rejects it and performs a full handshake, so the JA4 can vary inside the `fullHandshake` group as well.
- TLS 1.2: resumption uses the session ID or the `session_ticket` extension, which a ticket-capable client also sends on a full handshake. The JA4 is expected not to change.
- `connectionReused`: there is no new ClientHello. The request carries the JA4 of the connection's first handshake.

The design assumes that the edge JA4 is not one value per client until T10 shows otherwise (section 8.1), and does not rely on it for identity.

Decision:

- `NAZR_PROXY_HASH_TLS` controls whether the edge JA4 enters the hash. Its default is `true`, which is today's behaviour. The `cloudfront` preset sets it to `false`.
- When it is `false`, `serverComponents` does not add a `tls` key. The edge JA4 is still returned as the function's second result, so it still feeds `classifyInput` (the `ua_tls_mismatch` rule and the cohort key), `events.ja4`, `widget_reports.ja4`, the `/beacon` observation and `hasTLS`.
- When it is `true`, `tls = {"ja4": v}` as today.
- The preset's value moves to `true` only after T10 shows one JA4 per visitor in the deployment. That is an owner decision (section 19.2 decision 7), because flipping it changes every thumbmark of the deployment.

Two properties bind the builder.

1. **The hash of the client's final components equals the server's thumbmark.** This is the property `hash-agreement.spec.ts` computes (section 4.1). The server must therefore hash exactly the server components it returns. When `tls` is out of the hash it is also out of the response `components` and out of stored components.
2. **The stock client keeps working.** It returns the server's thumbmark and merges the returned `components` into its result, so nothing about the response shape may change.

Omitting `tls` from `components` satisfies both and is the baseline. Whether the edge JA4 is also shown to the caller somewhere outside `components` (for example a field under `info`) is left to the builder. A field outside `components` does not enter either hash.

Two side effects follow from an edge JA4 that varies.

- **`ua_tls_mismatch`.** The family lookup matches the whole JA4 string. A variant that is in neither the FoxIO database nor the learned `ua_ja4_observations` returns no family, and `uaTLSMismatch` returns false when no family is known. The rule therefore loses coverage on such requests and does not gain false positives. The builder does not need to special-case it. In a proxied deployment whose edge always sends the JA4 header there is a second limit: nazr asks a client to beacon only when it saw no JA4, so `ua_ja4_observations` stays empty and the rule fires only when `NAZR_JA4DB_URL` is configured. Phase A does not change that.
- **`correlation.ja4_match` in `siteverify`.** It is computed as `r.ja4 = e.ja4` between the widget report and the thumbmark event (`internal/store/widget.go`). Behind an edge those two requests can carry different JA4 values for one browser, so hosts would receive `ja4_match: false` for real browsers and the admin `ja4_mismatch` count would rise. Phase A changes no code for this. `docs/deploy-proxied.md` and `docs/widget.md` state that `ja4_match` is unreliable behind an edge, and T10 decides whether it later returns null when the JA4 came from the edge.

### 8.7 HTTP/3

Deployment guidance: switch HTTP/3 off on the distribution in front of nazr. Whether CloudFront sends JA3 and JA4 headers for HTTP/3 viewers is unverified (T2). If it does not, a browser that alternates between HTTP/2 and HTTP/3 alternates between having and not having a JA4, which splits its classification inputs and, under `NAZR_PROXY_HASH_TLS=true`, its thumbmark. `main` hashes no HTTP version field, so this is the only reason. The guidance is revisited when T2 and T3 have results. nazr accepts a JA4 that starts with `q` (the shape in section 8.4 allows it), so no code change is needed if the test shows such values.

### 8.8 What proxied mode does not have

Behind an edge that terminates TLS the following are absent: `tls.extensions`, `tls.ciphers`, `tls.groups`, `tls.sig_algs`, `tls.version`, `tls.sni`, `tls.alpn`, `tls.ja4_r`, the whole `h2` component, `events.h2fp` and the `h2_automation` rule.

- The offered values (the extension list, the offered ciphers, groups and signature algorithms, SNI, ALPN) and every HTTP/2 value are carried by no CloudFront or load balancer field documented as of 2026-12-25 (verified by absence from the documented field lists; no page states the negative).
- The negotiated values are documented: the TLS version and cipher in `CloudFront-Viewer-TLS` and the load balancer's `x-amzn-tls-*` headers, and the key exchange group and signature scheme in `CloudFront-Viewer-TLS-Details` (verified). nazr deliberately does not turn them into components. They describe what the edge chose and not what the client offered, and `tls.version` in terminate mode comes from the ClientHello. The `CloudFront-Viewer-TLS` string is kept on the event as `edge_tls`.

An edge function does not recover them either. A CloudFront Function or a Lambda@Edge function receives the request and the same `CloudFront-Viewer-*` values, and nothing of the TLS handshake, the HTTP/2 frames or TCP (verified by absence from their documented event structures, section 8.1). This is the cost of an edge that terminates TLS for as long as the edge does not report the offered values, and no phase of this design recovers it. Only a TCP passthrough path in terminate mode has them.

### 8.9 The hash differs between modes

The same browser gets a different server thumbmark in each mode, because the hashed server components differ.

| Component | terminate, HTTP/2 | terminate, HTTP/1.1 over TLS | proxied, `cloudfront` preset | proxied, legacy, JA4 header present | plain |
|---|---|---|---|---|---|
| `tls` | full | full | absent | `{ja4}` | absent |
| `h2` | present | absent | absent | absent | absent |
| `header.order` | browser's HTTP/2 order | sorted names | edge-reported order | proxy's HTTP/1.1 order with proxy-added names | client's HTTP/1.1 order |
| `ip` | socket or PROXY v2 | same | client-address header | client-IP header walk | socket or PROXY v2 |

Consequence: a deployment that changes mode, changes preset or flips `NAZR_PROXY_HASH_TLS` loses thumbmark continuity. `visitor.Resolver.Resolve` (`internal/visitor/resolver.go`) reuses a visitor when the body carries a known `visitorId`, so browsers that still hold the id the client keeps in `localStorage` keep their visitor and gain a second thumbmark row. Every other browser misses the thumbmark match and becomes a new visitor, and `uniqueness` restarts for the new thumbmarks. The deployment guide states this next to each of these switches.

### 8.10 Client port and the new columns

One goose migration, `apps/api/migrations/00007_edge.sql`:

| Table | Column | Type | Nullable | Meaning |
|---|---|---|---|---|
| `events` | `edge_trusted` | `boolean` | NULL | True or false when a trust check applied to the request. NULL when the mode is not `proxied` or no check is configured. |
| `events` | `client_port` | `integer` | NULL | The client's TCP source port. |
| `events` | `edge_tls` | `text` | NULL | The validated value of the `NAZR_EDGE_TLS_HEADER` header. |
| `widget_reports` | `edge_trusted` | `boolean` | NULL | As on `events`. |
| `widget_reports` | `client_port` | `integer` | NULL | As on `events`. |

`integer` is used for the port because PostgreSQL has no unsigned 16-bit type. No index is added in Phase A. The Down section drops the five columns.

Source of `client_port`:

| Mode and state | Source |
|---|---|
| terminate or plain | `Holder.RemoteAddr.Port()`. With `NAZR_PROXY_PROTOCOL` on this is already the PROXY v2 source port: `readProxyV2` returns it in the `netip.AddrPort` and `rawConn.start` stores it. It is kept on the holder today and never written anywhere. |
| proxied, edge-trusted, valid client-address header | The port from that header. |
| proxied, edge-trusted, no client-address header | NULL. The socket's port belongs to the proxy. |
| proxied, not edge-trusted | `Holder.PeerAddr.Port()`, because the socket peer is being treated as the client. |
| port 0 or no holder | NULL. |

The port is what joins an event to any external record of the same connection, such as a load balancer's access log or a flow log, where the address alone is shared by many clients. It costs four bytes a row to keep.

The edge JA3 needs no new column. It is written to the existing `events.ja3_hash char(32)`.

### 8.11 Request flow and the files each change touches

The per-request chain in `(*server).route` (`internal/server/server.go`) becomes `recover -> request ID -> header order -> edge -> metrics`. The new `edge` middleware runs after `headerOrder`, because `OrderFor` matches the queued capture against `r.Header` and must do so before the secret header is deleted from it.

| File | Change |
|---|---|
| `apps/api/internal/config/config.go` | New fields with `env` tags for the settings in 8.2 and 8.3. `Validate` gains the checks named there. `Load` applies the preset in proxied mode and turns `off` into "disabled" for the edge header settings. |
| `apps/api/internal/config/preset.go` (new) | The preset table and the function `Load` calls. |
| `apps/api/internal/conn/holder.go` | `Holder` and `HolderView` gain `PeerAddr netip.AddrPort`, the socket peer, copied in `Snapshot`. |
| `apps/api/internal/conn/listener.go` | `Accept` sets `PeerAddr` beside `RemoteAddr`. `rawConn.start` keeps overwriting only `RemoteAddr` from PROXY v2. |
| `apps/api/internal/server/edge.go` (new) | A type holding the per-request edge result: whether a check applied, whether it passed, the validated JA4, JA3, edge TLS string, client `netip.AddrPort` and the effective header order. The `edge` middleware that computes it, stores it in the request context and deletes the secret header. A handler reached without the middleware computes the result on demand, as `requestOrder` does for the order today, so tests that inject a holder with `WithHolder` or call `ClientIP` with a nil holder keep working. The validators of 8.4. The trusted-prefix list and the strip set are parsed once when the server is built, not per request. |
| `apps/api/internal/server/server.go` | `route` adds the middleware. `requestOrder` returns the effective order from the edge result. |
| `apps/api/internal/server/clientip.go` | `ClientIP` takes the edge result into account: not trusted gives the socket peer; trusted with a valid client-address header gives that address; trusted without one gives today's walk. `(*server).clientIP` also returns the client port. |
| `apps/api/internal/server/thumbmark.go` | `proxiedJA4` is replaced by a read of the edge result. `serverComponents` omits `tls` when the JA4 came from the edge and `NAZR_PROXY_HASH_TLS` is false. `handleThumbmark` sets `ev.EdgeTrusted`, `ev.ClientPort`, `ev.EdgeTLS`, and `ev.JA3Hash` from the edge JA3 when there is no ClientHello. |
| `apps/api/internal/server/beacon.go` | The second case of the JA4 switch reads the edge result. |
| `apps/api/internal/server/widget.go`, `interact.go` | `processWidgetReport` sets `rep.EdgeTrusted` and `rep.ClientPort`. Both handlers apply the verdict rule of 8.2 for an untrusted request. |
| `apps/api/internal/httpfp/order.go`, `component.go` | `EffectiveOrder` and `Component` accept one input that carries the header order and a flag saying that the order is to be used exactly as given even when empty. `EffectiveOrder` falls back to the keys of `r.Header` only when the flag is unset. The exact signature is the builder's choice. |
| `apps/api/internal/store/events.go`, `widget.go` | `Event` gains `EdgeTrusted *bool`, `ClientPort int` (0 stores NULL) and `EdgeTLS string` (empty stores NULL). `WidgetReport` gains the first two. The INSERT statements gain the columns. The new `widget_reports` columns are insert-only: they stay out of `widgetReportCols`, because `scanWidgetReport` scans that list by position for every `UPDATE ... RETURNING` in `UpgradeWidgetReport` and `MarkWidgetVerified`. `UpgradeWidgetReport` gains the condition `edge_trusted IS NOT FALSE` (8.2). |
| `apps/api/internal/server/server_test.go` | `TestServerComponentsStringifiable` and the two proxied tests follow the new signatures and the JA4 validation. |
| `apps/api/internal/server/metrics.go` | The two new counters, registered in `init`. The help text of `parseErrorsTotal`. |
| `apps/api/cmd/nazr/serve.go` | The start-up warning of 8.2 and the ignored-preset line of 8.3, in `runServer` after the logger is built. |
| `apps/api/migrations/00007_edge.sql` (new) | Section 8.10. |

## 9. Phase B: inline TCP capture

Phase B applies in terminate and plain modes. It is meaningless in proxied mode, where the accepted socket belongs to the proxy and both readings would describe the proxy. `serve` does not enable it there.

The part of Phase B specified for `main` is not built before FoxIO answers the question of section 9.2. The flagged part is not built without an agreement with FoxIO. Sections 9.3 to 9.6 and 9.8 are specified for `main` and implement no FoxIO-licensed method. Section 9.7 is flagged work. Flagged work in this area is not part of the public build and is not described here (section 22).

### 9.1 Facts the design rests on

| Fact | Status |
|---|---|
| `TCP_SAVE_SYN` set on a listening socket makes the kernel keep each connection's SYN. `TCP_SAVED_SYN` read on the accepted socket returns the network header (IPv4 or IPv6) and the TCP header. Available since Linux 4.3. | Verified (tcp(7), man-pages 6.20; kernel commit cd8ae852, whose message states the client-fingerprinting use). |
| The saved SYN can be read once. The kernel then frees it. A buffer that is too small returns `EINVAL` and reports the needed length. No saved SYN returns length 0. | Verified (kernel source, `net/ipv4/tcp.c`). |
| The option needs no capability. The handler only range-checks the value. | Verified from kernel source only. No documentation states it. |
| The IP TTL or hop limit is in the returned network header. | Verified (same sources). |
| `TCP_INFO` returns `struct tcp_info`, which has `tcpi_rtt`, `tcpi_rttvar` and `tcpi_min_rtt`. | Verified (kernel UAPI header `linux/tcp.h`). |
| `tcpi_rtt` is in microseconds, and reading `TCP_INFO` needs no capability. | Inferred. The research checked the field list only. The builder cites `tcp_get_info` in the kernel source for both in the capture file. |
| `golang.org/x/sys/unix` defines `TCP_SAVE_SYN` (0x1b) and `TCP_SAVED_SYN` (0x1c) and has `GetsockoptTCPInfo` with `TCPInfo.Rtt`. | Verified (x/sys v0.51.0, and v0.49.0 as pinned indirectly in nazr's `go.mod`, read in the module cache). |
| How `unix.GetsockoptString` treats binary data. | Unverified. The design avoids the question by not using it. |
| AWS Fargate permits `TCP_SAVE_SYN`. | Unverified. No AWS document or test report was found (test T14). |
| A Network Load Balancer with a TCP listener passes the client's SYN to the target with its options, window, MSS and TTL unchanged. | Unverified. AWS documents nothing about which TCP and IP header fields it preserves. That it rewrites the destination address, does not multiplex connections and uses a 9001 MTU are verified, and the last makes MSS the field most likely to differ (test T13). |
| With client IP preservation on, a target sees the client's source address and port. | Verified for the address. Verified by implication for the port (NLB troubleshooting page). |
| Two exceptions: an IPv6 client reaching an IPv4 target always appears with the load balancer's address, and for IP targets with a TCP listener preservation is off by default. | Verified (NLB target group attributes). `deploy/terraform/aws/modules/service/nlb.tf` sets it on. |
| Behaviour of `TCP_SAVED_SYN` when the listener is answering with SYN cookies. | Unverified. FoxIO's nginx module notes that JA4T is empty when no SYN is available (test T15). |

### 9.2 What is specified for `main` and what is flagged work

**For `main`: two kernel values.** Setting `TCP_SAVE_SYN`, reading the saved SYN and `TCP_INFO`, and storing the IP TTL and the round-trip time. The TTL is one byte of the IP header and the round-trip time is a field of `struct tcp_info`. Reading and storing them implements no FoxIO method and emits no JA4L string (section 9.4). That this is outside the FoxIO License is the author's reading and not FoxIO's statement. It is one of the points put to FoxIO (section 12.5), and for that reason this half is not built before the answer either. If the answer is that either value falls under a FoxIO-licensed method, this half becomes flagged work and leaves the plan for `main`. It is off unless `NAZR_TCP_CAPTURE` is set (section 9.6).

On `main` the capture keeps only those two values. It does not keep the saved SYN's bytes, parse its TCP options, or derive anything from the two values.

**Flagged work: JA4T and what derives from it.** Its design is not part of this document (section 22).

### 9.3 Capture hook in `internal/conn`

- `conn.Options` gains `TCPCapture bool`.
- A new exported function `conn.EnableSaveSYN(ln net.Listener) error` sets `TCP_SAVE_SYN` to 1 on the listening socket through the `*net.TCPListener`'s `SyscallConn`. `serve.go` calls it on the listener `net.Listen` returned, before `conn.Listen` wraps it, when `NAZR_TCP_CAPTURE` is true and the mode is not `proxied`. It logs one line at start: `tcp capture active`, or `tcp capture unavailable` with the reason (not Linux, `setsockopt` error, proxied mode). A failure never stops the server.
- `listener.Accept` (`internal/conn/listener.go`) reads both socket options immediately after `l.Listener.Accept()` returns and before the `rawConn` is built. At that point the connection is still the raw `*net.TCPConn`, the three-way handshake has completed, and the `Holder` is being constructed, so the results are stored without locking.
- The saved SYN is read with a raw `getsockopt` into a 512-byte buffer through `SyscallConn().Control`, not with a string helper. An IPv4 header is at most 60 bytes and a TCP header at most 60. The larger buffer leaves room for IPv6 extension headers. Length 0, `EINVAL` or any other error leaves the TTL absent.
- The TTL is byte 8 of an IPv4 header or byte 7 of an IPv6 header, chosen by the version nibble of the first byte. The buffer is not kept after that byte is read.
- `TCP_INFO` is read with `unix.GetsockoptTCPInfo`. A `Rtt` of 0 is stored as absent.
- `Holder` and `HolderView` gain `TTL uint8`, `HasTTL bool` and `RTTMicros uint32` (0 when absent), copied in `Snapshot`.
- The capture file carries `//go:build linux`, with a stub for other systems that leaves the fields empty.
- Cost: two system calls per accepted connection on the accept goroutine, and no allocation.

`golang.org/x/sys` becomes a direct dependency of `apps/api`.

### 9.4 The latency reading

**Latency, on `main`.** nazr stores the kernel's `tcpi_rtt` at accept, in microseconds (the unit is inferred, section 9.1), and the TTL. It does not call either value JA4L and does not emit a JA4L-format string, for two reasons. JA4L is defined from packet timestamps: the client form is half the time between the SYN-ACK and the ACK, followed by the TTL (verified, FoxIO blog and Zeek code). The kernel value is a smoothed estimate of the same interval and not the timestamp difference (inferred; FoxIO says nothing about kernel round-trip time).

`docs/signals.md` says that `tcp_rtt_us` and `tcp_ttl` are kernel values and not a JA4L, and gives no conversion. It also says that on a connection whose client address came from a PROXY protocol header both values describe the PROXY sender.

### 9.5 Storage

One goose migration, `apps/api/migrations/00008_tcp.sql`:

| Table | Column | Type | Nullable | Meaning |
|---|---|---|---|---|
| `events` | `tcp_ttl` | `smallint` | NULL | IPv4 TTL or IPv6 hop limit of the client's SYN, 0 to 255. |
| `events` | `tcp_rtt_us` | `integer` | NULL | `tcpi_rtt` at accept, in microseconds, capped at 2147483647. |
| `widget_reports` | `tcp_ttl` | `smallint` | NULL | As on `events`. |
| `widget_reports` | `tcp_rtt_us` | `integer` | NULL | As on `events`. |

`store.Event` and `store.WidgetReport` gain `TCPTTL *int16` and `TCPRTTMicros *int32`. They are set in `handleThumbmark` beside the JA3 assignment and in `processWidgetReport`. As in section 8.11, the `widget_reports` columns are insert-only and stay out of `widgetReportCols`. All requests on one connection carry the same two values, because they describe the connection.

Nothing is added to the map `serverComponents` returns. Nothing therefore enters the hash, the response `components`, stored components or the fixtures, and no stabilization rule changes in either language.

### 9.6 Settings

| Variable | Type | Default | Secret | Effect |
|---|---|---|---|---|
| `NAZR_TCP_CAPTURE` | bool | `false` | no | When true, `serve` sets `TCP_SAVE_SYN` and `Accept` reads the saved SYN and `TCP_INFO`. It has an effect on Linux, outside proxied mode. It is off by default because it starts storing two new values per event whose standing under the FoxIO License is not yet answered (section 9.2). |

### 9.7 Classification

This subsection is flagged work. It is not described here (section 22).

### 9.8 Behind a load balancer

Behind any load balancer the saved SYN is whatever the balancer sends. For a Network Load Balancer with a TCP listener, whether that is the client's own SYN is unverified (section 9.1). The documentation states the following.

- The TTL and the round-trip time behind an NLB are unverified until test T13 passes for the deployment.
- T13: capture on a target (`tcpdump` on an EC2 target, or the stored `tcp_ttl`, which gives the TTL only) and compare with a capture of the same connection's SYN on the client, with client IP preservation on and then off. Compare the TTL and, where a packet capture is available, the option order, MSS, window scale and window.
- With client IP preservation off the target sees the NLB's private address and a port the NLB allocated (verified), and the SYN's content in that mode is undocumented.
- With preservation on, an IPv6 client reaching an IPv4 target still appears with the balancer's address (verified), so for those visitors the client address, the TTL and the round-trip time may all describe the balancer. T13 includes an IPv6 client.
- PROXY protocol v2 carries addresses and ports and no SYN data (verified), so it cannot convey the TTL or anything else of the SYN.

## 10. Phase C: sensor ingest (flagged work, not built)

Phase C is the optional ingest of readings from an external sensor. The readings are outputs of FoxIO-licensed methods, so the phase is flagged work: behind the build-time feature flag, not on `main`, not part of the public build, and not built without a usage or licensing agreement with FoxIO. It is not built, and its design is not part of this document. The design is kept privately with the branch `ja4plus` (section 22).

## 11. Threat intelligence

Unchanged. The FoxIO JA4 database stays opt-in behind `NAZR_JA4DB_URL` and `NAZR_JA4DB_TOKEN`, with no default URL. The facts that justify leaving it so:

- `ja4db.com` redirects to `ja4db.foxio.io`, a login-gated application labelled "v1.0.0-Alpha Preview" (verified, page dated 2026-11-18).
- The API needs a bearer token. An unauthenticated request returns 403, and the old `/api/read/` path returns 404 (verified).
- Exports are for paid tiers, and full downloads are for the enterprise tier (verified, site text).
- No data licence is published. The site terms forbid reproduction and derivative works without written permission (the terms are verified; the absence of a data licence is the finding).

No data for flagged work is taken from that database.

## 12. Licensing: the decision, what it means, what stays open

This section is not legal advice. It records what the licence texts say, what the owner decided, and what the owner still has to decide. The author is not a lawyer.

### 12.1 Facts

- JA4, the TLS client method, is BSD 3-Clause, and FoxIO states it has no patent claim on it and plans none (verified, FoxIO README and `LICENSE-JA4`).
- Every other method, JA4H and JA4S included by name, and so JA4T, and "all future additions" are patent-pending and under the FoxIO License 1.1 (verified, README). The FAQ says "All JA4+ methods and associated detection logic are patent pending" (verified). No granted patent or application number was found (unverified; the patent office was not searched directly).
- The FoxIO License 1.1 grants use, modification and distribution only for non-commercial purposes. It counts internal business use that is not directly monetized as non-commercial. It says that providing the software on a hosted or managed service basis is not a non-commercial purpose, and that providing maintenance, support or development services for the software to others is not one either (verified, `LICENSE` section 2).
- The same licence requires that recipients receive the licence text or its URL (section 2), limits its patent licence to non-commercial use (section 3), forbids sublicensing (section 4) and ends the licence of anyone who brings a patent claim over the software (section 5) (verified).
- FoxIO's licence FAQ says a company that uses JA4+ to provide value to paying customers needs an OEM licence even when fingerprints are not exposed to them (verified).
- The FAQ says GPL-compatible licences do not include the FoxIO licence. It gives two ways a GPL program and JA4+ may be distributed together: communicating at arm's length (sockets, pipes, an API, a shell), "but communication via linking or memory sharing is not" allowed, or JA4+ shipped as a separately distributed plugin. It adds: "You cannot change the licensing of either component when you distribute it" (verified).
- FoxIO states that JA4+ "can and is being implemented into open source tools", and that with a permissive licence the FoxIO licence must be included and noted in the `LICENSE` or a `NOTICE` file (verified). The rule as read is stated for permissive licences.
- FoxIO does not address an implementation written without its reference code separately, and its FAQ and the projects it cites treat any implementation of a method as JA4+ under the FoxIO licence. Read literally, its FAQ means a JA4H implementation compiled into a GPL-3.0 binary cannot be distributed as a GPL work. Whether source that compiles only under a build tag may sit in a public GPL-3.0 repository is not addressed either (unverified). These are legal questions.

### 12.2 Where nazr stands today

- nazr is GPL-3.0. Today `internal/httpfp` holds a JA4H implementation that is compiled into the binary with no flag, and the published v0.1.0 image contains it. Phase 0 removes it. Its comments say it matches FoxIO's reference implementation. Whether it was written without the reference code is not recorded, FoxIO's treatment does not turn on it (section 12.1), and it is described to FoxIO as it is.
- Today the stable JA4H form is `header.ja4h`, which is part of the thumbmark hash. Phase 0 removes it.
- No file in the repository records a licensing position, and there is no `NOTICE` file.

### 12.3 The decisions

The owner decided on 2026-12-25, in this order.

1. JA4H, and every JA4+ method other than JA4, is off by default. The owner's reason is that they will not use another company's licensed work without a licence. The reason is ethical and not only a measure against risk, and nothing in this design is a way around the licence.
2. All FoxIO-related code moves off `main` to a separate branch. As made, the decision set the wait to end when FoxIO replies. Item 4 of this list sets the condition: a usage or licensing agreement with FoxIO. This replaces the earlier design, which kept the code on `main` behind a build tag. A tag keeps code out of binaries and leaves the source in the public repository, and the research gives no basis for treating source differently from binaries.
3. The published v0.1.0 image is removed (section 7.6).
4. Every mention of a FoxIO-licensed method and its use says that the method is behind a build-time feature flag and is not part of the public build without a usage or licensing agreement with FoxIO. The owner's instruction, verbatim: "i want any mention of foxio proprietary methods and their usage to be revised to say they are behind build-time feature flags and not part of the public build barring usage or licensing agreement with foxio itself". This is the third amendment of this document.

The fourth decision changes two things in the text and nothing in what `main` contains. The first is the wording. The rule and its short forms are defined at the top of this document and used at every mention, and section 7.6 requires the same wording in the repository's other documents when the removal lands. The second is the condition. What opens building, enabling, shipping or publishing a FoxIO-licensed method is a usage or licensing agreement with FoxIO. An answer from FoxIO that is not such an agreement opens nothing. The fourth decision does not move the flag onto `main`. The second decision stands: the flag and its code are on the unpublished branch, and the public build has neither.

Within the second decision these are the author's calls, which the owner may overrule: the branch is named `ja4plus`; it is created at the commit before the removal; it is kept out of the public repository, and out of every public remote, without an agreement with FoxIO (section 19.2 decision 11); the build-tag design becomes the branch's own work (section 22); and the capture half of Phase B, which the author reads as free of any FoxIO-licensed method, waits for FoxIO's answer (section 9.2). One more call was that the design text for flagged work stays in this document on `main`, as text and not code. The owner overruled it on 2026-12-25: the design of flagged work was removed from this document and is kept privately with the branch (section 22).

### 12.4 What it means

- After Phase 0 the public build, which is `main`, its builds and the images published from it, contains no FoxIO-licensed method. Those methods exist only behind the build-time flag, on the unpublished branch. JA4 stays, under BSD 3-Clause. Until Phase 0 ships, `main` and the v0.1.0 image compute JA4H with no flag.
- Every thumbmark changes once (section 7.3).
- No licence question attaches to running a release made from `main` after Phase 0, as far as the JA4+ suite goes.
- The JA4H source remains in the public history of `main`, in the v0.1.0 tag and in its source archive (section 7.7). The v0.1.0 image is removed once the Phase 0 release is published, with every package version that belongs to it (section 7.6).
- The project publishes nothing from the branch without an agreement with FoxIO that permits it: no source, no binary and no image.
- Use is a separate question from distribution. By FoxIO's FAQ, an operator that uses these methods to provide value to paying customers needs an OEM licence, and by the licence, providing them on a hosted or managed service basis is not a non-commercial purpose. The flag is therefore not a permission. Building or running the flagged code needs a usage or licensing agreement with FoxIO that covers the use.

### 12.5 What stays open for the owner

- **(a) The question to FoxIO, and what follows from its answer.** Recommended: ask in writing. This is the next step. An answer is not the condition: flagged code is built, enabled, shipped or published only under a usage or licensing agreement with FoxIO. The answer says whether such an agreement is possible and what it would cover: whether FoxIO-method source may be published at all, in what form (in the repository behind a build tag, in a separate repository, or as a separately distributed plugin), and whether the branch is ever built. Until there is an agreement the branch stays unpublished and unbuilt.
- **(b) Whether to relicense nazr, or add a GPL-3.0 section 7 additional permission**, so that a party that holds a FoxIO licence may lawfully combine the two. The lead engineer's reading, which is not legal advice: a permissive licence or a section 7 permission removes the GPL conflict and never the FoxIO terms. Recommended: decide after FoxIO's answer, and only if (c) is taken up or a licensed third party asks. No phase on `main` needs it.
- **(c) Whether to procure a licence at all.** Recommended: not now. Run a release from `main`, measure what it gives, and decide with that measurement. Without a licence or another usage agreement with FoxIO, no flagged method is built or run.
- **(d) Whether the branch may be pushed to a private remote.** It is not pushed publicly without an agreement with FoxIO. A private remote is the owner's call (section 19.2 decision 11).

The question to FoxIO is one message with these points: that nazr published a JA4H implementation in a GPL-3.0 repository and in the v0.1.0 image, described as it is (section 12.2), that it has been removed from the main branch and the image withdrawn, that the source remains in public history and in the v0.1.0 tag, and what FoxIO expects for that history; whether source for its methods may sit in a public GPL-3.0 repository when it compiles only under a tag that no distributed build sets; whether compiling and running such code in the project's own tests is a use it permits; whether reading and storing the kernel's TTL and round-trip time fall under JA4T or JA4L (section 9.2); and what usage or licensing agreement FoxIO offers for building and running its methods behind the flag. Points that concern only the design of flagged work are not listed here. Sending it is the owner's action. It is sent after the Phase 0 release is published and the v0.1.0 image is removed. Sent earlier, it states those two steps as planned, with their dates, and not as done. Neither Phase 0 nor Phase A waits for the answer.

## 13. Phases

Work on `main`:

| Phase | Content | Depends on | Blocks |
|---|---|---|---|
| 0 | Section 7: the branch is created, then JA4H and its tests leave `main`, fixtures are regenerated and the documents corrected. | Nothing. The decision is made (section 12.3) and the phase does not wait for FoxIO. | Every later phase, and the next release. |
| A | Section 8: edge trust, edge inputs, validation, header order, `NAZR_PROXY_HASH_TLS`, the new columns, the widget rule for untrusted requests, the deployment guide, the proxied smoke pass. | Phase 0 merged, because both change `internal/httpfp`, `internal/server/thumbmark.go` and `server_test.go`. Owner decision 6 is confirmed before it is released. | Any deployment behind a CDN. |
| A-live | Tests T1 to T3, T5 to T12, T17 and T18 on a real distribution. | Phase A deployed to a non-production environment behind a real distribution. It is a separate plan step, owned by whoever deploys the first distribution. | Flipping `NAZR_PROXY_HASH_TLS`, enabling HTTP/3, and any release that describes the `cloudfront` preset as stable. |
| A-fix | The corrections that T5, T6, T8, T9, T11, T17 and T18 require, as a versioned release. | A-live. | The first production event behind an edge. |
| B | Section 9, the part specified for `main`: capture and storage of the TTL and the round-trip time. | Phase 0, and FoxIO's answer on the reading of section 9.2. | Nothing on `main`. |
| B-live | Tests T13 to T15. | Phase B deployed with `NAZR_TCP_CAPTURE` on. T13 on `main` compares the TTL. The option fields need a packet capture on the target. | Describing the two values as the client's in that deployment. |

Flagged work. None of it is on `main` or in the public build, and none is built without a usage or licensing agreement with FoxIO. The table names the items only. Their design is not part of this document (section 22):

| Item | Content | Depends on |
|---|---|---|
| J1 | JA4H behind the flag. | A usage or licensing agreement with FoxIO and the owner's decision to proceed. |
| J2 | JA4H behind an edge. | J1, and Phase A on `main`. |
| J3 | JA4T and what derives from it. | J1, and Phase B on `main`. |
| J4 | Section 10: sensor ingest. | J1, and an owner decision to build. |

Phase A is merged with the lowercase rule and the two counters of section 8.5 before A-live has run. Its release note says that the pseudo-header handling and the count comparison may change thumbmarks once, when T5, T6 and T8 are recorded. Phase A-fix is the release that carries those corrections.

Phase 0 has no migration. Phase A takes `00007`. Phase B is built later and takes the next free number, which this document writes as `00008`. Both change `internal/conn/holder.go`, `internal/conn/listener.go`, `internal/server/thumbmark.go`, `internal/server/widget.go`, `internal/config/config.go`, the two store files, `serve.go` and `docs/signals.md`.

The message to FoxIO (section 12.5) is not a phase. It follows the Phase 0 release and the image removal. Its answer gates the capture half of Phase B. Flagged work needs more than the answer: a usage or licensing agreement with FoxIO.

## 14. Security and privacy

- **Forged edge headers.** Without the secret or outside the trusted peers, a request's edge headers are ignored and its row says `edge_trusted = false`. With neither configured, nazr warns at start and behaves as today, which is forgeable by anyone who can reach the listener.
- **A caller that bypasses the edge.** An untrusted request is still fingerprinted, resolves or creates a visitor and writes an event. Its evidence is weaker than a trusted request's and its classification is cleaner: it has no JA4, so `ua_tls_mismatch` cannot fire, and no rule penalises a missing JA4. Its address is the socket peer, which is the caller's own when it reaches the origin directly and the balancer's when it comes through a balancer without the edge, so the Tor, datacenter and VPN lookups can describe the balancer. For that reason an untrusted request never earns a widget token (section 8.2), and its `/thumbmark` rows are filtered by the flag. The deployment guide still requires that the origin is reachable only through the edge.
- **A forged secret header through the edge.** CloudFront overwrites a viewer-sent header that has the name of a configured custom origin header (verified, section 8.1), so a viewer cannot supply the secret through the edge.
- **Viewer-supplied `CloudFront-Viewer-*` headers.** Whether CloudFront overwrites them is unverified (T1). nazr cannot tell an edge-written header from a viewer-written one that the edge forwarded. Until T1 has a result, the deployment guide tells the operator to block, at the edge's web firewall, any viewer request that carries a header named like an edge input. That the web firewall can match on the presence of a header name is itself unverified (section 8.1), and the operator confirms it when writing the rule.
- **Secret handling.** Section 8.2. The secret is a deployment secret, tagged `secret:"true"`, redacted in `--print-config` and in the debug config line.
- **New stored data.** `client_port`, `edge_tls`, `tcp_ttl` and `tcp_rtt_us` describe a connection. They are pruned with their rows under `NAZR_EVENT_RETENTION`. None is in the response to the browser.
- **New response data.** None. `components.header` loses `ja4h` (section 7.3).
- **Rate limiting.** `/beacon` and `/log` limit per client address. On a request that is not edge-trusted the key is the socket peer, so a caller that bypasses the edge is limited as one client.
- **Metrics.** The new counters have no address, user agent or key in their labels.

## 15. Testing and proofs

### 15.1 Live tests the design rests on

Each test described here names the result that changes a decision. T1 to T7, T10, T11, T13 and T14 are the tests the design was approved with. T8, T9, T12 and T15 to T18 were added while writing, because the design relies on their answers. T1 to T3, T5 to T12, T17 and T18 need a real CloudFront distribution and are run in phase A-live (section 13). T4 and T16 belong to flagged work, are not described here and are not run for `main`.

| Test | Question | How | If the answer is no or unexpected |
|---|---|---|---|
| T1 | Does CloudFront overwrite or drop a viewer-supplied `CloudFront-Viewer-*` header? | Send forged headers through a distribution, under the managed all-viewer policy and under the custom policy, and read what the origin receives. | The web-firewall block on those header names becomes a permanent requirement in the deployment guide, not an interim one. |
| T2 | Are the JA3 and JA4 headers present for HTTP/3 viewers? | With HTTP/3 switched on for the test on a non-production distribution, read both headers at the origin for a request that the browser's own tools show as HTTP/3. | HTTP/3 stays off in front of nazr. |
| T3 | Does the JA4 for an HTTP/3 viewer start with `q`? | Same capture. | If it starts with `t`, or is absent, the guidance in 8.7 is rewritten to match. No code change either way. |
| T4 | Flagged work only. Not described here (section 22). | | Not run for `main`. |
| T5 | What case do names in `CloudFront-Viewer-Header-Order` have for HTTP/2 and HTTP/3 viewers, and do pseudo-headers appear? | Compare the header with the browser's own request as seen in a client-side capture. | Case: no change, nazr lowercases. Pseudo-headers present: the parser in 8.5 gains a rule to drop them, because splitting `:authority` on `:` yields a token `authority` that looks like a header name. |
| T6 | Does the order value include Cookie and Referer, and does the count header count them? | Send a request with both, and one with neither. | If the list and the count agree, nothing changes. If the list omits them while the count includes them, every request with a cookie would take the sorted fallback and every request without one would not, so the comparison in 8.5 step 2 must subtract them or the count header is set to `off`. If they are absent from the list, `header.order` behind the edge also lacks two names that terminate mode has, which is recorded in `docs/signals.md`. |
| T7 | Does an application load balancer preserve header order to targets? | Send a fixed header order through a load balancer to a target that logs the raw head. | It matters only where no order header is configured. If order is not preserved, an ALB-only deployment has no stable sniffed order, and a setting that forces the sorted fallback for every request is added then. It is not built before the test shows the need. |
| T8 | Does `CloudFront-Viewer-Header-Count` equal the number of names in the order value for an untruncated request, including repeated fields? | Same capture as T5, with a repeated header. | If they differ systematically, `NAZR_HEADER_COUNT_HEADER` is set to `off` in the preset and truncation is detected by length alone. |
| T9 | How does `CloudFront-Viewer-Address` spell an IPv6 viewer? | Request over IPv6. | The parser in 8.4 already accepts the three plausible spellings. A fourth is added if seen. |
| T10 | How many distinct edge JA4 values does one visitor show? | From stored events, count distinct `ja4` per visitor and per TLS version, and report the count beside the handshake label, both read from `edge_tls`. The label alone cannot separate the cases of section 8.6 (a rejected ticket inside `fullHandshake`, an inherited JA4 under `connectionReused`). | One per visitor: the owner may set `NAZR_PROXY_HASH_TLS=true` (section 19.2 decision 7). More than one, which is what the design assumes (section 8.1): it stays false for good, `ua_tls_mismatch` is documented as covering only JA4 values the family table knows, and `siteverify` returns `ja4_match` as null when the JA4 came from the edge, or documents it as unreliable there. |
| T11 | Does CloudFront's JA4 string equal nazr's own JA4 for the same ClientHello? | Point the same browser at a terminate-mode nazr outside the edge deployment, for example the Compose stack, and at the distribution, and compare `events.ja4`. | Not equal or not FoxIO-shaped: the validator in 8.4 is adjusted, and the family table and `ua_ja4_observations` cannot be shared between a terminate deployment and a proxied one. |
| T12 | Do `User-Agent`, `Accept`, `Accept-Encoding`, `Accept-Language` and the client hints reach the origin unmodified, and do `x-api-key`, `Origin`, `Referer`, `Content-Type`, `Host` and the `OPTIONS` preflights arrive? | Compare origin-side values with the browser's, and run the demo's thumbmark and widget flows through the edge. | Any header the edge rewrites or drops is either fixed in the edge's configuration or, for a fingerprint input, recorded as a mode difference in 8.9. |
| T13 | Does a Network Load Balancer pass the client's SYN unchanged? | Section 9.8, with an IPv4 and an IPv6 client. | The TTL and the round-trip time behind an NLB describe the balancer, and the guide says so. |
| T14 | Does Fargate permit `TCP_SAVE_SYN`? | Run a build of `main` with `NAZR_TCP_CAPTURE=true` in a task and read the start-up line and the `tcp_ttl` of one event. | Phase B is unavailable on Fargate. Nothing else changes, because the failure is a logged no-op. |
| T15 | What does `TCP_SAVED_SYN` return when the listener answers with SYN cookies? | Force SYN cookies with a sysctl on a test host. | Expected: length 0, stored as NULL. Anything else is handled in the capture file. |
| T16 | Flagged work only. Not described here (section 22). | | Not run for `main`. |
| T17 | Does a CloudFront Function or a Lambda@Edge function that adds, removes or rewrites request headers at viewer-request change what `CloudFront-Viewer-Header-Order` and `CloudFront-Viewer-Header-Count` report? | Attach a function that adds one header, removes one and rewrites one, and compare the two values with and without it. | Until it has a result, the deployment guide says not to edit request headers in a viewer-request function on nazr's paths. If the report changes, that rule becomes permanent, because the reported order would describe the function's output and not the viewer's request. |
| T18 | Does CloudFront's request to the origin keep the viewer's header order? | Send a fixed header order through a distribution, several times, to an origin that logs the raw request head, and compare. | The design assumes it does not (section 8.1). If it does, nothing changes for a deployment on the preset, which takes the order from the edge's report. The guide may then say that a deployment without an order header gets a usable sniffed order behind CloudFront, subject to T7 for the balancer. |

### 15.2 Unit tests

- **Phase 0:** section 7.5.
- **`internal/config`:** preset fills absent and empty variables and does not override set ones. The preset is not applied outside proxied mode. An explicit strip list replaces the preset's. `off` disables an input, and `off` on the order header leaves a preset count header harmless. Each new validation rule. `Redacted` hides `NAZR_PROXY_SECRET`.
- **`internal/server`, edge trust:** the forged-header cases, each asserting that the edge headers are ignored, the client is the socket peer and `edge_trusted` is false: no secret header; wrong secret; right secret from a peer outside `NAZR_TRUSTED_PROXIES`; two secret headers; no holder and an unparseable `r.RemoteAddr` with the list set. The trusted cases: first of two secrets; second of two secrets; secret only; peer only. The legacy case: neither configured gives today's behaviour and NULL.
- **`internal/server`, widget verdicts:** an untrusted report that classifies clean is stored and answered as `inconclusive`, with no token and no interactive offer. An untrusted `/widget/interact` request answers `interactive_failed` with no token. The same two requests from a trusted peer, and with no check configured, behave as today.
- **`internal/server`, secret hygiene:** after the middleware, `r.Header` has no secret header; `header.order` and stored components contain neither its name nor its value.
- **`internal/server`, validation:** one accept and one reject per row of the table in 8.4, including an unbracketed IPv6 `ip:port`.
- **`internal/server`, header order:** edge order used as reported, with a viewer-sent `via` kept and the secret header's name removed; count mismatch gives the sorted fallback; a 7,680-character value gives the fallback; an untrusted request with an order header configured gives the fallback; strip list removes names from the sniffed order and from the fallback; prefix entries; a sniffed order emptied by stripping stays empty; an empty strip set leaves today's output unchanged byte for byte; setting only the secret leaves the thumbmark unchanged.
- **`internal/server`, hash:** with `NAZR_PROXY_HASH_TLS=false` the response has no `components.tls`, the event has `ja4`, and the hash equals the hash of the returned components merged with the client's.
- **`internal/httpfp`:** the exact-order flag.
- **`internal/conn`** (constraint `linux`, Phase B): a loopback connection yields a TTL and a round-trip time on the holder. On other systems the holder fields are empty.
- **`internal/store`:** the new columns round-trip, including NULLs, read back with a direct query. A report inserted with the new columns is still returned by `MarkWidgetVerified` and `UpgradeWidgetReport`. `UpgradeWidgetReport` returns `ErrNotFound` for a report whose `edge_trusted` is false.

### 15.3 End-to-end and smoke

- **Proxied e2e with a fake edge.** A Go test starts the server in proxied mode behind a real TCP listener and puts an `httputil.ReverseProxy` in front as the edge. The fake edge sets the six CloudFront-named headers and the secret. The test asserts the client address and port, `header.order` equal to the order the fake edge reported, and that the same request sent directly to the origin port is served with `edge_trusted = false`. A real listener is needed because header-order capture happens in `internal/conn`.
- **Hash agreement in proxied mode.** A Playwright spec in `apps/demo/e2e` beside `hash-agreement.spec.ts` runs the fork client against a nazr in proxied mode with the `cloudfront` preset behind a small reverse proxy. It computes the hash the way the existing spec does, with the fork's exported `stableStringify` and `hash` over the result's `components`, and asserts that it equals the returned thumbmark. That proves property 1 of section 8.6. For the stock client the spec repeats the assertions of `stock-client.spec.ts` (thumbmark format, visitor id, classification) in the same setup, which proves property 2. The stock client is not part of the hash assertion, because it exposes no hash to compare.
- **Compose.** A new override `deploy/compose/compose.proxied.yml` runs the API in proxied mode on plain HTTP with a secret. `deploy/compose/smoke.sh` gains a `proxied` pass that posts once with the secret, a JA4 header and a client-address header, and once without the secret. The script reads responses and metrics only and has no access to event rows, so it asserts that `.info.ip_address.ip_address` is the supplied address in the first response and is not in the second, and that `/metrics` shows `nazr_edge_requests_total` with `trusted="true"` and `trusted="false"`. The check count in `CLAUDE.md` and `docs/deploy-compose.md` (21 today, unchanged by Phase 0) is updated.

## 16. Documentation changes

Phase 0's edits are in section 7.6. The rest belong to the phase that makes the change they describe. An edit in this table that names a FoxIO-licensed method uses the sentence of section 7.6.

| File | Change |
|---|---|
| `docs/deploy-proxied.md` (new) | The deployment guide for proxied mode behind a CDN and an application load balancer: the origin request policy with header behaviour `allViewerAndWhitelistCloudFront` and its six headers, the viewer headers and the `OPTIONS` method that must reach the origin (8.5), `NAZR_WIDGET_ISSUER` set, viewer HTTP redirected to HTTPS because the JA3 and JA4 headers exist only for HTTPS requests, the origin secret header (not named `x-amz-*` or `x-edge-*`) and its rotation with two values, `NAZR_TRUSTED_PROXIES` set to the balancer's subnets, an origin that is reachable only through the edge (section 14), that a request which fails the edge check never earns a widget token (8.2), HTTP/1.1 to the target and an HTTP health check on `/healthz`, HTTP/3 off, the web-firewall block on viewer-sent edge header names, no caching of dynamic routes, what is lost (8.8), that `ja4_match` is unreliable behind an edge and that `ua_tls_mismatch` fires there only with `NAZR_JA4DB_URL` configured (8.6), no editing of request headers in a viewer-request function on nazr's paths until T17 has a result, the continuity cost of each switch (8.9), and the first-hour checks using the two new counters, read as a drop in the `trusted="true"` rate. |
| `docs/deploy-aws.md` | The sentence "Do not put an ALB, CloudFront, API Gateway or a TLS listener on the NLB in front of it" is amended. It says that doing so replaces the client's handshake, lists what is lost, and points to `docs/deploy-proxied.md` for doing it safely. The NLB design stays the one that gives the full signal set. |
| `docs/protocol.md` | Connection modes: the `proxied` row and its bullet. The sentence "Headers are trusted regardless of the peer" is replaced by the trust rule. The "Deviations from the design spec" list gains the edge inputs. |
| `docs/configuration.md` | Every new variable, in the tables' existing format, and in the `--print-config` listing the file reproduces. The preset's strip list in full. The note that a secret cannot contain a comma. The secrets list gains `NAZR_PROXY_SECRET`. |
| `deploy/compose/.env.example` | The proxied block gains the new variables, commented out like the existing three. |
| `docs/deploy-compose.md` | The description of what the smoke script checks, the check count, and the new override file. |
| `docs/widget.md` | `correlation.ja4_match` is unreliable behind an edge (8.6). A report from a request that fails the edge check is `inconclusive` at best and gets no interactive offer (8.2). |
| `docs/signals.md` | The server components table (`tls` absent under `NAZR_PROXY_HASH_TLS=false`; where `header.order` comes from behind an edge). The `ua_tls_mismatch` note on edge JA4 values. Phase B: a section on the TTL and the round-trip time, which says that the two kernel values are not a JA4L, that JA4L and JA4T are FoxIO-licensed methods behind a build-time feature flag and not part of the public build without a usage or licensing agreement with FoxIO, and what the two values describe on a PROXY protocol connection (9.4). |
| `README.md` | The mode table's `proxied` row. Phase B: the signal status table gains a TCP row for the TTL and the round-trip time, which does not name JA4T or JA4L, and "Deferred" loses "TCP capture". |
| `docs/superpowers/specs/2026-10-21-nazr-design.md` | Beyond the Phase 0 note: section 2 keeps JA4T and QUIC as non-goals, says of JA4T what section 7.6 requires, and points to this document for the TTL and the round-trip time. |
| `CLAUDE.md` | Phase A: the stability list gains that under the `cloudfront` preset the edge JA4 is not in the hash (`NAZR_PROXY_HASH_TLS`). The smoke check count. Phase B: that nothing from TCP capture is ever a component. |

Documentation changes for flagged work are not listed here (section 22).

## 17. Backward compatibility

A deployment that sets none of the new variables keeps its thumbmarks, its stored columns and its responses, with these exceptions. The first applies to every deployment.

1. **`header.ja4h` leaves the hash (Phase 0).** Every deployment that upgrades gets new thumbmarks, a `components.header` without `ja4h` and an empty `events.ja4h` in new rows (section 7.3). No release keeps the thumbmarks of v0.1.0. The release note says so.
2. **JA4 validation.** In proxied mode a `NAZR_JA4_HEADER` value that is not a FoxIO-form JA4 is now dropped (8.4). A proxy that forwards something else loses its `tls` component, which changes its thumbmarks. The value is also lowercased before use, where today it is only trimmed, so a proxy that sends a valid JA4 with uppercase characters gets a different `tls.ja4` and different thumbmarks. The release note says both.
3. **Peer check.** A deployment that already sets `NAZR_TRUSTED_PROXIES` and whose immediate peer is not in the list has its edge headers ignored after the upgrade (8.2). This is a correct configuration today: with a CDN in front of a local reverse proxy, the list names the CDN's ranges for the client-IP walk and the socket peer is the local proxy. Its widget reports then also stop at `inconclusive` (8.2). Such a deployment adds its immediate peer to the list. `nazr_edge_requests_total{trusted="false"}` shows the condition, and the release note describes it.
4. **Start-up warning.** A proxied deployment with neither check configured logs one new warning.
5. **`off`.** `NAZR_JA4_HEADER=off` now disables the input. Today it names a header called `off`.

The migrations are additive. Existing rows have NULL in every new column. No new variable is required. No response key is added. The stock client and the fork need no release.

## 18. Work a deployment behind an edge needs that this design does not contain

A production deployment behind an edge relies on work in nazr that no phase of this document designs. Each item needs its own spec. Several of them were found by an internal audit of 2026-12-25, which is not published. Each item is stated here in full and does not depend on that audit.

Before a first deployment:

- The first versioned release that contains both Phase 0 and Phase A, which is the Phase 0 release of section 7.6 if Phase A has merged by then and the one after it otherwise. Red CI on `main` no longer stands in its way: the CI run for `7630a75` succeeded (read with `gh` on 2026-12-25).
- A way to create an API key without printing its verify secret.
- Log lines that monitoring can alert on: one per retention prune, and a periodic line with the counts of trusted, untrusted and unchecked requests, of header orders by source (edge, fallback, sniffed), of edge parse errors by kind, of widget verdicts by kind, and of 429 answers. nazr counts no widget verdict today (`internal/server/metrics.go`).
- Route groups on separate listen addresses, so that the admin routes and `siteverify` can be kept off the public listener, where the load balancer in front cannot filter by path.

Before production data:

- The A-fix release (section 13).
- Retention for visitor rows.

Before the widget is used:

- A second check on `siteverify`: verification of a bearer token from a configured issuer.
- Signing keys kept outside the database, or encrypted in it.
- A way for the first verify secret to reach its store without passing through a log.

For an admin API that an operator console calls. Without one, keys are managed with the command line:

- Verification of short-lived service tokens from a configured issuer on the admin routes.
- A way to change an existing key's origins and rate limit: a `keys update` subcommand and an admin route.
- A log line for each admin action.

For a backend service that reads a visitor's identity from nazr:

- A server-to-server route that returns a visitor's thumbmark and visitor id, with the bearer-token check named above for `siteverify`.

## 19. Decisions: made, and open for the owner

Decision numbers are stable across the amendments of this document. A decision that has been made keeps its number in section 19.1.

### 19.1 Made

All by the owner on 2026-12-25 unless a line says otherwise.

- **FoxIO-licensed methods are not used without a licence** (section 12.3). It replaced the four licensing options this document first offered.
- **All FoxIO-related code moves off `main` to a separate branch** (sections 7 and 22). It replaced the build-tag design as what `main` contains. As made, it set the wait to end when FoxIO replies, and the next decision sets the condition: a usage or licensing agreement with FoxIO.
- **Every mention of a FoxIO-licensed method and its use says that the method is behind a build-time feature flag and is not part of the public build without a usage or licensing agreement with FoxIO** (section 12.3 item 4, and the rule at the top of this document). The owner's instruction, verbatim: "i want any mention of foxio proprietary methods and their usage to be revised to say they are behind build-time feature flags and not part of the public build barring usage or licensing agreement with foxio itself". It makes an agreement with FoxIO, and not an answer alone, the condition for building, enabling, shipping or publishing such a method. It does not put a flag on `main`. Section 7.6 carries the same wording into the repository's other documents when Phase 0 lands.
- **Decision 4. The published v0.1.0 image is removed**, once the release that contains Phase 0 is published (section 7.6). The git tag and its source archive are not touched.
- **Decision 5. An untrusted request never earns a widget pass.** A request that fails the edge check when a check is configured is served, recorded with `edge_trusted = false`, and never receives a widget verdict better than `inconclusive` (section 8.2).
- **`main` has one build variant and no tagged tests** (section 7.2). It follows from the move to a branch.
- **Rulings for Phase A, given on 2026-12-25 after this document was written.** They settle decisions 6, 7 and 10 of section 19.2 and confirm the lead engineer's calls for Phase A.
  - Decision 6: the peer check reuses `NAZR_TRUSTED_PROXIES`. The release note describes the one affected configuration (section 17, item 3).
  - Decision 7: `NAZR_PROXY_HASH_TLS` stays `false` under the `cloudfront` preset permanently. A deployment opts in. A preset never changes a hash after release.
  - Decision 10: HTTP/3 in front of nazr is off and documented as unsupported until the live tests prove support.
  - The interactive widget step is closed to untrusted requests, as section 8.2 proposed.
  - The three behaviour changes of section 17, items 2 and 5, are accepted with a release note.
  - Phase A merges before A-live. Its release note calls the `cloudfront` preset provisional.
  - The Phase A plan covers the code, migration `00007`, the deployment guide and the proxied smoke pass. A-live is a separate plan, and nothing from section 18 is pulled in.
  - The Phase 0 release ships first and on its own. Phase A is a later release.
- **Edge presets are a general mechanism** (section 8.3). Decided in principle. `cloudfront` is the only preset that ships.

The lead engineer's calls within those decisions, which the owner may overrule: the branch name `ja4plus` and its creation at the commit before the removal (section 7.7); that `events.ja4h` stays as an unused column and that `store.Event` loses its field (section 7.2); the exported `EffectiveOrder` as the only seam (section 7.2); that the capture half of Phase B is specified for `main` and waits for FoxIO's answer all the same (section 9.2); that "the flag" in the owner's instruction is the build tag `ja4plus` with the runtime setting `NAZR_JA4PLUS` under it (the terms at the top of this document); that the interactive widget step is also closed to untrusted requests (section 8.2); and that `client_port` stays in Phase A (section 8.10). One further call, that the design text for flagged work stays in this document on `main`, was overruled by the owner on 2026-12-25 (section 12.3).

### 19.2 Open

The body of this document states a baseline for each, so that planning does not wait. The owner confirms or overrides.

- **Decision 1. The question to FoxIO (section 12.5 (a)).** Recommended: send it in writing, after the Phase 0 release and the image removal. The answer alone opens nothing. Flagged code is built or published only under a usage or licensing agreement with FoxIO, and the answer says whether one is possible and in what form.
- **Decision 2. Relicensing, or a GPL-3.0 section 7 additional permission (section 12.5 (b)).** Recommended: decide after FoxIO's answer, and only if decision 3 is taken up or a licensed third party asks.
- **Decision 3. Procuring a FoxIO licence (section 12.5 (c)).** Recommended: not now. Measure what a release from `main` gives first.
- **Decision 6 (made on 2026-12-25, section 19.1). The peer check on an existing variable (section 17, item 3).** The design reuses `NAZR_TRUSTED_PROXIES` for the peer check, which changes behaviour for one existing configuration. The alternative is a separate new variable for the peer list, which changes nothing for anyone and leaves two lists to keep in step. Recommended: reuse, with the release note, because nazr has one versioned release and no known deployment in the affected shape. Phase A is planned on reuse, and the switch is a configuration change (section 8.2).
- **Decision 7 (made on 2026-12-25, section 19.1). `NAZR_PROXY_HASH_TLS` under the `cloudfront` preset after T10.** If the edge JA4 proves to be one value per visitor, moving the preset to `true` adds JA4 to the hash and changes every thumbmark of every deployment on the preset. Recommended: leave the preset at `false` permanently and let a deployment opt in, so a preset never changes a hash after release.
- **Decision 8. The TCP capture default (section 9.6).** Proposed for `main`: `NAZR_TCP_CAPTURE` defaults to `false`. It waits for FoxIO's answer (section 9.2). A second part of this decision concerns flagged work only. It is not described here (section 22) and waits for an agreement with FoxIO.
- **Decision 9. Phase C.** Flagged work. Recommended: do not build.
- **Decision 10 (made on 2026-12-25, section 19.1). HTTP/3 in front of nazr** once T2 and T3 have results. Recommended until then: off.
- **Decision 11. Whether the branch `ja4plus` may be pushed anywhere (section 7.7).** New with the second amendment. Baseline: it is not pushed to the public repository or to any public remote without an agreement with FoxIO, because a pushed branch is as public as `main` and flagged code is not part of anything public. Recommended: keep the baseline, and if a second copy is wanted, use a private remote that only the owner can read. At creation the branch holds nothing that is not already in `main`'s public history, so the question matters from its first new commit.

## 20. Left to the builder

- The exact Go signature for the order and the exact-order flag in `internal/httpfp`, and the name and shape of the per-request edge type in `internal/server/edge.go`.
- Whether the edge JA4 is exposed in the response outside `components`, under the two properties in 8.6.
- Handling of pseudo-headers in the order value once T5 has run.
- The reverse proxy used by the Playwright spec and how `global-setup.ts` starts a second API in proxied mode.
- The wording of the deployment guide and release notes.
- Whether `parsePrefixes` results and the strip set live on the `server` struct or in a small type of their own.

Not left to the builder: any addition to `serverComponents`' key set, any change to `fingerprint`, `jsnum`, `rules.go` or `options.ts`, the default of any setting named in this document, the rule that `main` holds no FoxIO-licensed method and no tag, stub, setting or test vector for one, and the wording that section 7.6 requires wherever a document names such a method.

## 21. What was verified and what was not

### 21.1 Verified against a primary source on 2026-12-25

| Fact | Source |
|---|---|
| CloudFront header names, formats, the 7,680-character truncation, HTTPS-only JA3 and JA4, the count and order mismatch remark | CloudFront developer guide, `adding-cloudfront-headers.html` |
| Custom origin headers: overwrite of a viewer-sent name, forbidden name prefixes | CloudFront developer guide, `add-origin-custom-headers.html` |
| Origin request policy header behaviours | CloudFront API reference, `API_OriginRequestPolicyHeadersConfig.html` |
| Which headers the managed policy lacks; 10 headers per policy | `using-managed-origin-request-policies.html`, `cloudfront-limits.html` |
| No TLS extension list, cipher list, HTTP/2 or TCP data in any documented CloudFront surface (by absence) | Function event structure, Lambda@Edge event structure, connection functions, real-time and standard log references |
| CloudFront HTTP/3 support toward viewers | Distribution settings reference, CloudFront FAQ |
| ALB header additions, header case, no TLS fingerprint to targets | ELB user guide `how-elastic-load-balancing-works.html`, ALB `header-modification.html`, access log reference |
| NLB: flow-hash layer 4, destination rewrite, no multiplexing, client IP preservation, 9001 MTU | NLB introduction, target groups, target group attributes, troubleshooting |
| PROXY protocol v2 contents on NLB | AWS networking blog, 2024-07-16; target group attributes |
| `TCP_SAVE_SYN`, `TCP_SAVED_SYN`, Linux 4.3, IPv4 and IPv6 | tcp(7) man-pages 6.20; kernel commit cd8ae852 |
| No capability check; one read; `EINVAL`; length 0 | Kernel source `net/ipv4/tcp.c`, `tcp_input.c` |
| `struct tcp_info` fields | Kernel UAPI `linux/tcp.h` |
| `unix.TCP_SAVE_SYN`, `unix.TCP_SAVED_SYN`, `GetsockoptTCPInfo` | `golang.org/x/sys/unix` v0.51.0 and v0.49.0 |
| Fargate adds only `SYS_PTRACE`; no privileged containers | ECS API reference `KernelCapabilities`; Fargate security considerations |
| Network Firewall: Suricata 8.0.3; `ja3.hash`, `ja3s.hash`, `ja4.hash`; three log types, none a general TLS or SSH metadata log | Network Firewall document history, logging pages, Suricata keyword documentation |
| Zeek package coverage; Wireshark plugin coverage | FoxIO `zeek` README, FoxIO `wireshark` directory |
| JA4+ method list (15, plus JA4L-Delta) | FoxIO README |
| JA4, JA4H, JA4T, JA4L definitions | FoxIO `technical_details`, Zeek reference code, FoxIO blogs of 2023-09-26 and 2024-04-23 |
| JA4 BSD 3-Clause; all else FoxIO License 1.1, patent pending; licence terms; FAQ statements on GPL and OEM | FoxIO README, `LICENSE`, `LICENSE-JA4`, `License FAQ.md` |
| ja4db login gate, token, paid exports, site terms | `ja4db.foxio.io`, `foxio.io/terms-and-conditions` |

### 21.2 Inferred

- CloudFront always terminates viewer TLS, so a target never sees the viewer's ClientHello.
- A custom origin header does not appear in the viewer header order CloudFront reports (section 8.5).
- The edge JA4 may differ between a handshake that offers a TLS 1.3 ticket and one that does not, and is expected not to differ for TLS 1.2 resumption (section 8.6).
- `tcpi_rtt` is in microseconds, and `TCP_INFO` needs no capability.
- Packet capture needs `NET_RAW` or `NET_ADMIN`.
- eBPF is unavailable on Fargate.
- `tcpi_rtt` at accept approximates the SYN-ACK to ACK interval, and half of it approximates the first JA4L section. nazr emits no JA4L in any build, and the public build stores the kernel value under its own name (section 9.4). JA4L is a FoxIO-licensed method and is not part of the public build.
- The sniffer giving up after any of its stop conditions makes sniffed order unreliable behind a balancer that sends such requests to targets, for example with chunked bodies.

### 21.3 Unverified, and assumed

Each is a row of section 15.1: T1 to T18. Two of them stand behind assumptions the design makes (section 8.1): T10 for the edge JA4 not being one value per client, and T18 for the origin-side header order not being the viewer's. In addition:

- Any granted FoxIO patent or application number.
- Whether source for a FoxIO-licensed method may sit in a public GPL-3.0 repository behind a build tag (section 12). Whether the existing JA4H code was written without the reference code is not recorded (section 12.2).
- Whether the edge's web firewall can block on the presence of a header name.
- Whether a Fargate task's default capability set permits packet capture.
- Whether reading and storing the kernel's TTL and round-trip time fall under a FoxIO method (section 9.2).
- That Cloudflare, Fastly, Akamai, HAProxy or nginx can supply the edge inputs, and in what form (section 8.3).
- The complete set of header names CloudFront adds to an origin request.
- How `unix.GetsockoptString` treats binary data.

### 21.4 Checked in nazr's code

Read at `bee57e3`: `apps/api/internal/conn` (`listener.go`, `peek.go`, `proxyproto.go`, `holder.go`, `h1sniff.go`), `apps/api/internal/server` (`thumbmark.go`, `clientip.go`, `server.go`, `beacon.go`, `widget.go`, `metrics.go`), `apps/api/internal/httpfp`, `apps/api/internal/classify`, `apps/api/internal/config/config.go`, `apps/api/internal/store` (`events.go`, `widget.go`), `apps/api/internal/ipintel` (`service.go`, `component.go`, `maxmind.go`), `apps/api/cmd/nazr/serve.go`, `apps/api/migrations`, `packages/thumbmark/src/options.ts` and `functions/index.ts`, and during review `internal/server/server_test.go`, `siteverify.go`, `internal/classify/classify_test.go`, `apps/api/package.json`, `.github/workflows/ci.yml`, `deploy/compose/smoke.sh` and `apps/demo/e2e` (`hash-agreement.spec.ts`, `stock-client.spec.ts`). For the first amendment, at the same commit: `apps/api/internal/httpfp` with its tests, `apps/api/internal/fingerprint/rules.go`, `apps/api/migrations/00001_init.sql`, `apps/api/internal/config/config_test.go`, `apps/api/cmd/nazr/main.go`, `apps/api/Dockerfile`, `.github/workflows/release.yml`, `packages/thumbmark/scripts/fixtures.ts`, `apps/api/testdata/fixtures`, `apps/demo/e2e/preflight-stability.spec.ts`, and the documents section 16 names. For the second amendment, at `7630a75`: `apps/api/internal/httpfp` with its tests again, every use of `ja4h` and of the `httpfp` package outside `docs/superpowers` (found by search), `internal/server/thumbmark.go`, `server_test.go`, `widget.go` and `interact.go`, `internal/store/events.go`, `store_test.go` and `UpgradeWidgetReport` in `widget.go`, `internal/ipintel/ja4db.go` with `testdata/ipintel/ja4db.json`, `packages/thumbmark/scripts/fixtures.ts`, `apps/demo/e2e/preflight-stability.spec.ts`, and the passages of `README.md`, `CLAUDE.md`, `docs/protocol.md` and `docs/signals.md` that section 7.6 changes. Every file, function, setting and column named in this document without the word "new" exists there as described. Nothing in nazr was run.

## 22. Branch `ja4plus`: flagged work for FoxIO-licensed methods (design not part of this document)

> **FoxIO-licensed methods are behind a build-time feature flag and are not part of the public build without a usage or licensing agreement with FoxIO.**

The design for flagged work is not part of this document. It was removed from this document on 2026-12-25 and is kept privately with the branch `ja4plus`, which is not pushed publicly (section 7.7). Nothing of it is built without a usage or licensing agreement with FoxIO and the owner's decision to proceed (section 12.5).
