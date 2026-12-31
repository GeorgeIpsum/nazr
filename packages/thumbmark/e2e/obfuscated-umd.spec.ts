import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "@playwright/test";

const UMD = resolve(import.meta.dirname, "../dist/thumbmark.umd.js");
// Firefox's console line for a script-src violation caused by eval or Function.
const FIREFOX_BLOCKED_EVAL = /Content-Security-Policy: .*blocked a JavaScript eval \(script-src\)/;

test.describe("obfuscated UMD bundle", () => {
    test("ships no source map and no readable string literals", () => {
        const src = readFileSync(UMD, "utf8");
        expect(src).not.toContain("sourceMappingURL");
        // Plain literals and dotted property names in the readable build. The
        // rc4 string array must hide every one. Component registry keys are
        // not checked: the obfuscator cannot move them (see obfuscate.mjs),
        // and they travel in plain JSON on every request regardless.
        for (const literal of [
            "getHighEntropyValues",
            "fullVersionList",
            "maxTextureDimension2D",
            "api_endpoint",
            "sendBeacon",
        ]) {
            expect(src, literal).not.toContain(literal);
        }
    });

    test("produces the same components and thumbmark as the readable ESM build", async ({
        page,
    }) => {
        await page.goto("http://localhost:3333/index.html");

        const result = await page.evaluate(async () => {
            const umd = await new (globalThis as any).ThumbmarkJS.Thumbmark().get();
            const esmModule = await import("/dist/thumbmark.esm.js" as string);
            const esm = await new esmModule.Thumbmark().get();
            return { umd, esm };
        });

        expect(result.umd.thumbmark).toMatch(/^[0-9a-f]{32}$/);
        expect(result.umd.components).toEqual(result.esm.components);
        expect(result.umd.thumbmark).toBe(result.esm.thumbmark);
    });

    test("runs under a strict CSP without unsafe-eval", async ({ page, browserName }) => {
        const violations: string[] = [];
        page.on("pageerror", (e) => violations.push(String(e)));
        page.on("console", (m) => {
            if (m.type() !== "error") return;
            // Firefox alone also writes the blocked eval that the next test
            // pins to the console. That one message is left to that test; any
            // other error still fails this one.
            if (browserName === "firefox" && FIREFOX_BLOCKED_EVAL.test(m.text())) return;
            violations.push(m.text());
        });
        await page.goto("http://localhost:3333/csp.html");

        const thumbmark = await page.evaluate(async () => {
            return (await new (globalThis as any).ThumbmarkJS.Thumbmark().get()).thumbmark;
        });

        expect(thumbmark).toMatch(/^[0-9a-f]{32}$/);
        expect(violations).toEqual([]);
    });

    test("the only CSP violation is debugProtection's blocked eval", async ({ page }) => {
        // This pins accepted behaviour of debugProtection, which the bundle
        // keeps on by decision. The obfuscator's debugProtection
        // (scripts/obfuscate.mjs) calls the Function constructor with
        // "debugger" once at load. The CSP blocks the call and the obfuscator's
        // own try/catch swallows the EvalError, so the thumbmark is still
        // computed, but in every browser the page gets one
        // securitypolicyviolation event, and a host that collects CSP reports
        // gets one on every load. The test holds the count at exactly that one
        // violation: a second one, or none, means the bundle changed.
        await page.addInitScript(() => {
            const seen: string[] = [];
            (globalThis as any).__cspViolations = seen;
            document.addEventListener("securitypolicyviolation", (e) => {
                seen.push(`${e.effectiveDirective} ${e.blockedURI}`);
            });
        });
        await page.goto("http://localhost:3333/csp.html");

        // The thumbmark is awaited first, so every component has run by the
        // time the violations are read.
        const seen = await page.evaluate(async () => {
            await new (globalThis as any).ThumbmarkJS.Thumbmark().get();
            return (globalThis as any).__cspViolations as string[];
        });

        expect(seen).toEqual(["script-src eval"]);
    });
});
