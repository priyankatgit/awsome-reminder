import { describe, expect, it } from "vitest";
import type { Item } from "./api";
import { bodyLines, clipBody, copyText, excerpt, firstCode, isNoteLine, noteTitleText, wrapBody } from "./note";

const item = (text: string, description: string): Item => ({ text, description }) as unknown as Item;

describe("isNoteLine", () => {
  it("matches note: in any case after leading spaces", () => {
    expect(isNoteLine("note: x")).toBe(true);
    expect(isNoteLine("  NOTE:x")).toBe(true);
    expect(isNoteLine("Note:")).toBe(true);
  });

  it("needs the colon right after note", () => {
    expect(isNoteLine("notes: x")).toBe(false);
    expect(isNoteLine("note x")).toBe(false);
    expect(isNoteLine("a note: x")).toBe(false);
  });
});

describe("noteTitleText", () => {
  it("is the trimmed text after the prefix", () => {
    expect(noteTitleText("  note:   restart worker #pmx  ")).toBe("restart worker #pmx");
    expect(noteTitleText("note:  ")).toBe("");
  });
});

describe("wrapBody", () => {
  it("fences text with its trailing newlines trimmed", () => {
    expect(wrapBody("ls -la\n")).toBe("```\nls -la\n```");
  });

  it("keeps text that already has a fence", () => {
    expect(wrapBody("x\n```js\ny\n```")).toBe("x\n```js\ny\n```");
  });

  it("uses \\n line endings", () => {
    expect(wrapBody("a\r\nb\r\n")).toBe("```\na\nb\n```");
  });
});

describe("clipBody", () => {
  it("is null when empty or 20 000 characters or more", () => {
    expect(clipBody("")).toBeNull();
    expect(clipBody("  \n ")).toBeNull();
    expect(clipBody(null)).toBeNull();
    expect(clipBody(undefined)).toBeNull();
    expect(clipBody("a".repeat(20000))).toBeNull();
  });

  it("wraps anything else", () => {
    expect(clipBody("docker ps")).toBe("```\ndocker ps\n```");
    expect(clipBody("a".repeat(19999))).toBe("```\n" + "a".repeat(19999) + "\n```");
  });
});

describe("firstCode", () => {
  it("is the first fenced block's content", () => {
    expect(firstCode("intro\n```sh\nnpm ci\n```")).toBe("npm ci");
    expect(firstCode("```\na\nb\n```\n```\nc\n```")).toBe("a\nb");
  });

  it("is null without a fence", () => {
    expect(firstCode("just prose")).toBeNull();
  });

  it("closes only on a line that starts with a fence", () => {
    expect(firstCode("```\necho ```x\nmore\n```")).toBe("echo ```x\nmore");
  });

  it("is null for an empty block", () => {
    expect(firstCode("```\n```")).toBeNull();
    expect(firstCode("```sh\n  \n```")).toBeNull();
  });
});

describe("copyText", () => {
  it("copies the first code block", () => {
    expect(copyText(item("t", "see\n```\nmake\n```"))).toBe("make");
  });

  it("falls back to the description, then the title", () => {
    expect(copyText(item("t", "  plain words \n"))).toBe("plain words");
    expect(copyText(item("the title", ""))).toBe("the title");
  });

  it("falls back to the description when the block is empty", () => {
    expect(copyText(item("t", "run it\n```\n```"))).toBe("run it\n```\n```");
  });
});

describe("excerpt", () => {
  it("is the first code line when the body starts with a fence", () => {
    expect(excerpt("```bash\nsudo systemctl restart w\n```")).toBe("sudo systemctl restart w");
  });

  it("strips Markdown markers from the first non-empty line", () => {
    expect(excerpt("\n\n## Deploy steps\nmore")).toBe("Deploy steps");
    expect(excerpt("> quoted")).toBe("quoted");
    expect(excerpt("- item one")).toBe("item one");
    expect(excerpt("* star")).toBe("star");
    expect(excerpt("12. twelfth")).toBe("twelfth");
    expect(excerpt("")).toBe("");
  });
});

describe("bodyLines", () => {
  it("shows the first lines without the fences", () => {
    expect(bodyLines("```\na\nb\nc\nd\n```", 3)).toEqual({ lines: ["a", "b", "c"], more: true });
    expect(bodyLines("```\nls\n```", 3)).toEqual({ lines: ["ls"], more: false });
  });
});
