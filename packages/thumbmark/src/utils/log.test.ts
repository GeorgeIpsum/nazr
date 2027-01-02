import { defaultOptions } from "../options";
import { logThumbmarkData } from "./log";

describe("logThumbmarkData", () => {
    let fetchMock: jest.Mock;

    function loggedPayload() {
        const call = fetchMock.mock.calls.find(([url]) => url.includes("/log"));
        return JSON.parse(call![1].body);
    }

    beforeEach(() => {
        sessionStorage.clear();
        fetchMock = jest.fn(() => Promise.resolve({ ok: true, status: 200 }));
        global.fetch = fetchMock as unknown as typeof fetch;
    });

    test("posts to ${api_endpoint}/log when api_endpoint is provided", async () => {
        await logThumbmarkData(
            "abc123",
            {},
            { ...defaultOptions, api_endpoint: "https://self.example/" },
        );

        expect(fetchMock).toHaveBeenCalledTimes(1);
        expect(fetchMock.mock.calls[0][0]).toBe("https://self.example/log");
    });

    test("does not send api_key in the logged options", async () => {
        await logThumbmarkData("abc123", {}, { ...defaultOptions, api_key: "secret-key" });

        expect(loggedPayload().options).not.toHaveProperty("api_key");
        expect(JSON.stringify(fetchMock.mock.calls[0][1])).not.toContain("secret-key");
    });

    test("does not echo canvas_probe in the logged options", async () => {
        await logThumbmarkData("abc123", {}, {
            ...defaultOptions,
            canvas_probe: { draw: () => {}, width: 12, height: 9 },
        } as typeof defaultOptions);

        expect(loggedPayload().options).not.toHaveProperty("canvas_probe");
        expect(fetchMock.mock.calls[0][1].body).not.toContain("canvas_probe");
    });

    test("sends experimental as null and never contacts the experimental host", async () => {
        await logThumbmarkData("abc123", { screen: { width: 100 } }, defaultOptions);

        expect(loggedPayload().experimental).toBeNull();
        expect(loggedPayload().thumbmark).toBe("abc123");
        for (const [url] of fetchMock.mock.calls) {
            expect(url).not.toContain("experimental.thumbmarkjs.com");
        }
    });

    test("marks the session before doing any network work", async () => {
        let markedDuringFetch: string | null = null;
        fetchMock.mockImplementation(() => {
            markedDuringFetch = sessionStorage.getItem("_tmjs_l");
            return Promise.resolve({ ok: true, status: 200 });
        });

        await logThumbmarkData("abc123", {}, defaultOptions);

        expect(markedDuringFetch).toBe("1");
    });

    test("never rejects when the log endpoint is down", async () => {
        fetchMock.mockImplementation(() => Promise.reject(new TypeError("Failed to fetch")));

        await expect(logThumbmarkData("abc123", {}, defaultOptions)).resolves.toBeUndefined();
    });

    test("posts errors only when there are some", async () => {
        await logThumbmarkData("abc123", {}, defaultOptions);
        expect(loggedPayload()).not.toHaveProperty("errors");

        fetchMock.mockClear();
        await logThumbmarkData("abc123", {}, defaultOptions, [
            {
                type: "component_timeout",
                message: "Component 'audio' timed out",
                component: "audio",
            },
        ]);
        expect(loggedPayload().errors).toHaveLength(1);
    });

    test("never sends api_key or metadata, and leaves the caller's options untouched", async () => {
        const options = {
            ...defaultOptions,
            logging: true,
            api_key: "secret",
            metadata: { user: "u1" },
            api_endpoint: "https://self.example",
        };
        const snapshot = { ...options };

        await logThumbmarkData("abc123", {}, options);

        expect(fetchMock.mock.calls[0][0]).toBe("https://self.example/log");
        const body = fetchMock.mock.calls.find(([url]) => url.includes("/log"))![1].body as string;
        expect(body).not.toContain("secret");
        expect(body).not.toContain("u1");
        const logged = loggedPayload().options;
        expect(logged).not.toHaveProperty("api_key");
        expect(logged).not.toHaveProperty("metadata");
        expect(logged.logging).toBe(true);
        expect(options).toEqual(snapshot);
        expect(options.api_key).toBe("secret");
        expect(options.metadata).toEqual({ user: "u1" });
    });

    test("never sends a metadata function's result", async () => {
        await logThumbmarkData(
            "abc123",
            {},
            {
                ...defaultOptions,
                metadata: () => ({ order: "A-17" }),
            },
        );

        expect(loggedPayload().options).not.toHaveProperty("metadata");
        expect(fetchMock.mock.calls[0][1].body).not.toContain("A-17");
    });

    test("does not send nonce in the logged options", async () => {
        const options = { ...defaultOptions, nonce: "page-nonce-1" };

        await logThumbmarkData("abc123", {}, options);

        expect(loggedPayload().options).not.toHaveProperty("nonce");
        expect(fetchMock.mock.calls[0][1].body).not.toContain("page-nonce-1");
        expect(options.nonce).toBe("page-nonce-1");
    });

    test("logs only these top-level keys", async () => {
        await logThumbmarkData("abc123", { screen: { width: 100 } }, defaultOptions);

        expect(Object.keys(loggedPayload()).sort()).toEqual([
            "components",
            "experimental",
            "options",
            "path",
            "thumbmark",
            "version",
        ]);
    });
});
