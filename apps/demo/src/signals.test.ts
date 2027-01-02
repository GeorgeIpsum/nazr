import { describe, expect, it } from "vitest";
import { splitSignals } from "./signals";

describe("splitSignals", () => {
  it("keeps the server's all-boolean signals as flags, in order", () => {
    expect(splitSignals({ headless_ua: false, webdriver: true })).toEqual({
      flags: [
        ["headless_ua", false],
        ["webdriver", true],
      ],
      values: [],
    });
  });

  it("puts the local declared-bot strings in the value list, not among the flags", () => {
    expect(
      splitSignals({
        declared_bot: true,
        declared_bot_name: "claude-agent",
        declared_bot_operator: "anthropic",
        declared_bot_kind: "agent",
      }),
    ).toEqual({
      flags: [["declared_bot", true]],
      values: [
        ["declared_bot_name", "claude-agent"],
        ["declared_bot_operator", "anthropic"],
        ["declared_bot_kind", "agent"],
      ],
    });
  });

  it("leaves out null and undefined: not determined is neither on nor off", () => {
    expect(
      splitSignals({
        declared_bot: false,
        declared_bot_name: null,
        declared_bot_operator: null,
        declared_bot_kind: null,
        timezone_country_mismatch: null,
        later: undefined,
      }),
    ).toEqual({ flags: [["declared_bot", false]], values: [] });
  });

  it("shows a value of any other type as JSON", () => {
    expect(splitSignals({ count: 3, list: ["a"], empty: "" })).toEqual({
      flags: [],
      values: [
        ["count", "3"],
        ["list", '["a"]'],
        ["empty", ""],
      ],
    });
  });

  it("returns nothing for missing signals", () => {
    expect(splitSignals(undefined)).toEqual({ flags: [], values: [] });
    expect(splitSignals(null)).toEqual({ flags: [], values: [] });
    expect(splitSignals({})).toEqual({ flags: [], values: [] });
  });
});
