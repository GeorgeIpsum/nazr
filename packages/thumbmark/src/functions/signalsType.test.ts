// nazr: the type of info.signals after the sync to upstream v1.14.0. It is
// upstream's open block with the fork's ua_tls_mismatch beside it. That block
// is where every sync conflicts, and a dropped key would still compile
// elsewhere because the index signature takes any name. Each typed line below
// stops compiling when its key leaves the type: an unnamed key is `unknown`.
import type { DeclaredBotKind } from "../utils/declaredBot";
import type { infoInterface } from "./api";

type Signals = NonNullable<infoInterface["signals"]>;

describe("the type of info.signals", () => {
    test("names the fork's key beside upstream's and stays open", () => {
        const signals: Signals = {
            ua_tls_mismatch: true,
            timezone_country_mismatch: null,
            declared_bot: true,
            declared_bot_name: "claude-agent",
            declared_bot_operator: "anthropic",
            declared_bot_kind: "agent",
            // A key the type does not name, as a nazr server sends several.
            headless_ua: false,
        };

        const tls: boolean | undefined = signals.ua_tls_mismatch;
        const timezone: boolean | null | undefined = signals.timezone_country_mismatch;
        const declared: boolean | null | undefined = signals.declared_bot;
        const name: string | null | undefined = signals.declared_bot_name;
        const operator: string | null | undefined = signals.declared_bot_operator;
        const kind: DeclaredBotKind | null | undefined = signals.declared_bot_kind;
        const unnamed: unknown = signals.headless_ua;

        expect([tls, timezone, declared, name, operator, kind, unnamed]).toEqual([
            true,
            null,
            true,
            "claude-agent",
            "anthropic",
            "agent",
            false,
        ]);
    });

    test("reads an unnamed key as unknown, which a comparison narrows", () => {
        // Open to any value: upstream documents numbers and string lists too.
        const signals: Signals = { webdriver: true, later: ["a"], count: 3 };

        // @ts-expect-error an unnamed key is unknown, not boolean: the release note says so.
        const flag: boolean = signals.webdriver;

        expect(flag).toBe(true);
        expect(signals.webdriver === true).toBe(true);
    });
});
