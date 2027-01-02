import type { ThumbmarkResponse } from "@nazr/thumbmark";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearVisitor, DEFAULT_ENDPOINT, loadState, saveState } from "./state";

/** A localStorage over a Map, with the index order of insertion. */
class MemoryStorage implements Storage {
  private readonly items = new Map<string, string>();
  get length(): number {
    return this.items.size;
  }
  clear(): void {
    this.items.clear();
  }
  getItem(key: string): string | null {
    return this.items.get(key) ?? null;
  }
  key(index: number): string | null {
    return [...this.items.keys()][index] ?? null;
  }
  removeItem(key: string): void {
    this.items.delete(key);
  }
  setItem(key: string, value: string): void {
    this.items.set(key, value);
  }
  keys(): string[] {
    return [...this.items.keys()];
  }
}

/** A localStorage whose every access throws, as with storage blocked by the browser. */
const blocked = new Proxy({} as Storage, {
  get() {
    throw new DOMException("The operation is insecure.", "SecurityError");
  },
});

const result = {
  thumbmark: "0123456789abcdef0123456789abcdef",
  components: { screen: { colorDepth: 24 }, tls: { ja4: "t13d1516h2_8daaf6152771_02713d6af862" } },
  info: { visitor: { id: "01JH0000000000000000000000", isNew: false } },
  version: "1.12.0",
  visitorId: "01JH0000000000000000000000",
} as unknown as ThumbmarkResponse;

describe("demo state", () => {
  let storage: MemoryStorage;

  beforeEach(() => {
    storage = new MemoryStorage();
    vi.stubGlobal("localStorage", storage);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  describe("loadState", () => {
    it("returns the defaults from an empty storage", () => {
      expect(loadState()).toEqual({ endpoint: DEFAULT_ENDPOINT, apiKey: "", lastResult: null });
      expect(DEFAULT_ENDPOINT).toBe("https://localhost");
    });

    it("returns what saveState stored", () => {
      const state = {
        endpoint: "https://nazr.example:8443",
        apiKey: "nzr_abc",
        lastResult: result,
      };
      saveState(state);
      expect(loadState()).toEqual(state);
    });

    it("stores under the nazr_demo_ keys, with the result as JSON", () => {
      saveState({ endpoint: "https://nazr.example", apiKey: "nzr_abc", lastResult: result });
      expect(storage.keys().sort()).toEqual([
        "nazr_demo_apiKey",
        "nazr_demo_endpoint",
        "nazr_demo_lastResult",
      ]);
      expect(storage.getItem("nazr_demo_endpoint")).toBe("https://nazr.example");
      expect(storage.getItem("nazr_demo_apiKey")).toBe("nzr_abc");
      expect(JSON.parse(storage.getItem("nazr_demo_lastResult") as string)).toEqual(result);
    });

    it("round-trips a state with no result", () => {
      saveState({ endpoint: "https://nazr.example", apiKey: "", lastResult: null });
      expect(storage.getItem("nazr_demo_lastResult")).toBe("null");
      expect(loadState()).toEqual({
        endpoint: "https://nazr.example",
        apiKey: "",
        lastResult: null,
      });
    });

    it("drops a corrupted result and keeps the endpoint and key", () => {
      storage.setItem("nazr_demo_endpoint", "https://nazr.example");
      storage.setItem("nazr_demo_apiKey", "nzr_abc");
      storage.setItem("nazr_demo_lastResult", '{"thumbmark":"0123');
      expect(loadState()).toEqual({
        endpoint: "https://nazr.example",
        apiKey: "nzr_abc",
        lastResult: null,
      });
    });

    it("falls back to the default endpoint when the stored one is empty", () => {
      storage.setItem("nazr_demo_endpoint", "");
      expect(loadState().endpoint).toBe(DEFAULT_ENDPOINT);
    });

    it("returns the defaults when storage throws", () => {
      vi.stubGlobal("localStorage", blocked);
      expect(loadState()).toEqual({ endpoint: DEFAULT_ENDPOINT, apiKey: "", lastResult: null });
    });
  });

  describe("saveState", () => {
    it("overwrites the previous state", () => {
      saveState({ endpoint: "https://one.example", apiKey: "nzr_one", lastResult: result });
      saveState({ endpoint: "https://two.example", apiKey: "nzr_two", lastResult: null });
      expect(loadState()).toEqual({
        endpoint: "https://two.example",
        apiKey: "nzr_two",
        lastResult: null,
      });
    });

    it("does not throw when storage throws", () => {
      vi.stubGlobal("localStorage", blocked);
      expect(() =>
        saveState({ endpoint: "https://nazr.example", apiKey: "nzr_abc", lastResult: result }),
      ).not.toThrow();
    });
  });

  describe("clearVisitor", () => {
    it("removes every thumbmark_ key, returns them, and leaves the rest", () => {
      saveState({ endpoint: "https://nazr.example", apiKey: "nzr_abc", lastResult: result });
      storage.setItem("thumbmark_visitor_id", "01JH0000000000000000000000");
      storage.setItem("thumbmark_last_api_call", "{}");
      storage.setItem("thumbmarkish", "kept: no underscore after the prefix");
      storage.setItem("other", "kept");

      const removed = clearVisitor();

      expect(removed.sort()).toEqual(["thumbmark_last_api_call", "thumbmark_visitor_id"]);
      expect(storage.keys().sort()).toEqual([
        "nazr_demo_apiKey",
        "nazr_demo_endpoint",
        "nazr_demo_lastResult",
        "other",
        "thumbmarkish",
      ]);
      expect(loadState().lastResult).toEqual(result);
    });

    it("returns an empty list when there is nothing to remove", () => {
      storage.setItem("other", "kept");
      expect(clearVisitor()).toEqual([]);
      expect(storage.keys()).toEqual(["other"]);
    });

    it("returns an empty list on a second call", () => {
      storage.setItem("thumbmark_visitor_id", "01JH0000000000000000000000");
      expect(clearVisitor()).toEqual(["thumbmark_visitor_id"]);
      expect(clearVisitor()).toEqual([]);
    });

    it("returns an empty list when storage throws", () => {
      vi.stubGlobal("localStorage", blocked);
      expect(clearVisitor()).toEqual([]);
    });
  });
});
