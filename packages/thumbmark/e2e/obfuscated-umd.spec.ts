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

    test("classifies declared bots like the readable ESM build", async ({ page }) => {
        // declaredBot.ts holds 45 regular-expression literals and builds one
        // more from String.raw template literals, and the obfuscator rewrites
        // strings. One user agent per kind of rule, one per branch of the
        // generic pattern, and user agents that declare nothing.
        const chrome =
            "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36";
        const expected: [string, { name: string; operator: string; kind: string } | null][] = [
            // crawler, fetcher, agent, automation
            [
                "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)",
                { name: "gptbot", operator: "openai", kind: "crawler" },
            ],
            [
                "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; ChatGPT-User/1.0; +https://openai.com/bot",
                { name: "chatgpt-user", operator: "openai", kind: "fetcher" },
            ],
            [
                "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-Agent/1.0) Chrome/158.0.0.0 Safari/537.36",
                { name: "claude-agent", operator: "anthropic", kind: "agent" },
            ],
            [
                "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/126.0.0.0 Safari/537.36",
                { name: "headless-chrome", operator: "unknown", kind: "automation" },
            ],
            // order: the specific token wins over the one it contains
            [
                "Mozilla/5.0 (compatible; Google-Agent/1.0; Googlebot/2.1)",
                { name: "google-agent", operator: "google", kind: "agent" },
            ],
            // an alternation, and a pattern with an escaped slash and a digit class
            [
                "Mozilla/5.0 (compatible; bingpreview/2.0)",
                { name: "bingbot", operator: "microsoft", kind: "crawler" },
            ],
            [
                "Mozilla/5.0 (compatible; Yeti/1.1; +https://naver.me/spd)",
                { name: "yeti", operator: "naver", kind: "crawler" },
            ],
            [
                "Mozilla/5.0 (compatible; YandexImages/3.0; +http://yandex.com/bots)",
                { name: "yandexbot", operator: "yandex", kind: "crawler" },
            ],
            // a rule token preceded by a letter belongs to another word
            [`${chrome} XCCBot`, { name: "unknown", operator: "unknown", kind: "crawler" }],
            // the generic pattern, one user agent per branch
            [
                "Mozilla/5.0 (Linux; Android 14) Example/1.0 (+https://example.com/about)",
                { name: "unknown", operator: "unknown", kind: "crawler" },
            ],
            [
                "Mozilla/5.0 (compatible; Example/1.0; https://example.com/about)",
                { name: "unknown", operator: "unknown", kind: "crawler" },
            ],
            [`${chrome} ShapBot/0.1`, { name: "unknown", operator: "unknown", kind: "crawler" }],
            [`${chrome} (some bot)`, { name: "unknown", operator: "unknown", kind: "crawler" }],
            [
                `${chrome} (WebCrawler here)`,
                { name: "unknown", operator: "unknown", kind: "crawler" },
            ],
            [`${chrome} DateNightBot`, { name: "unknown", operator: "unknown", kind: "crawler" }],
            ["ArcSpanScraper (x86_64)", { name: "unknown", operator: "unknown", kind: "crawler" }],
            // nothing declared
            [chrome, null],
            [
                "Mozilla/5.0 (Linux; Android 13; CUBOT KINGKONG 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36",
                null,
            ],
            [
                "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:128.0) Gecko/20100101 Firefox/128.0",
                null,
            ],
            ["", null],
        ];
        await page.goto("http://localhost:3333/index.html");

        const result = await page.evaluate(
            async (userAgents) => {
                const umd = (globalThis as any).ThumbmarkJS;
                const esm = await import("/dist/thumbmark.esm.js" as string);
                return {
                    umd: userAgents.map((ua) => umd.classifyUserAgent(ua)),
                    esm: userAgents.map((ua) => esm.classifyUserAgent(ua)),
                    umdSignals: userAgents.map((ua) => umd.declaredBotSignals(ua)),
                    esmSignals: userAgents.map((ua) => esm.declaredBotSignals(ua)),
                };
            },
            expected.map(([ua]) => ua),
        );

        expect(result.esm).toEqual(expected.map(([, bot]) => bot));
        expect(result.umd).toEqual(result.esm);
        expect(result.umdSignals).toEqual(result.esmSignals);
        expect(result.umdSignals[2]).toEqual({
            declared_bot: true,
            declared_bot_name: "claude-agent",
            declared_bot_operator: "anthropic",
            declared_bot_kind: "agent",
        });
    });

    test("without an API the obfuscated UMD reports the local signals and sends nothing", async ({
        page,
    }) => {
        const requests: string[] = [];
        page.on("request", (r) => requests.push(r.url()));
        await page.goto("http://localhost:3333/index.html");

        const result = await page.evaluate(async () => {
            const r = await new (globalThis as any).ThumbmarkJS.Thumbmark().get();
            return { info: r.info, keys: Object.keys(r.components) };
        });

        expect(result.info.uniqueness).toEqual({ score: "api only" });
        expect(Object.keys(result.info.signals).sort()).toEqual([
            "declared_bot",
            "declared_bot_kind",
            "declared_bot_name",
            "declared_bot_operator",
        ]);
        expect(typeof result.info.signals.declared_bot).toBe("boolean");
        expect(result.keys).not.toContain("signals");
        expect(requests.filter((u) => !u.startsWith("http://localhost:3333/"))).toEqual([]);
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
