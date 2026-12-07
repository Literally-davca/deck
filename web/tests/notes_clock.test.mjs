// Run: node --test tests/notes_clock.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import {
  parseMarkdownBlocks,
  safeMarkdownHref,
  toggleTaskLine,
  utf8ByteLength,
} from "../src/lib/notesMarkdown.ts";
import { formatClockZone, formatCountdown } from "../src/lib/clock.ts";

test("parseMarkdownBlocks parses headings, tasks, bullets, paragraphs and inline formatting", () => {
  const src = [
    "# Server Notes",
    "",
    "- [ ] Restart **caddy** on `my_host_name`",
    "- [x] Check *backups* and __alerts__",
    "* Plain bullet with _italic_ word",
    "Unclosed *star and `tick and [bracket",
  ].join("\r\n");

  const blocks = parseMarkdownBlocks(src);
  assert.equal(blocks.length, 5);

  assert.equal(blocks[0].type, "heading");
  assert.equal(blocks[0].level, 1);
  assert.equal(blocks[0].line, 0);
  assert.deepEqual(blocks[0].tokens, [{ type: "text", text: "Server Notes" }]);

  assert.equal(blocks[1].type, "task");
  assert.equal(blocks[1].checked, false);
  assert.equal(blocks[1].line, 2);
  assert.deepEqual(blocks[1].tokens, [
    { type: "text", text: "Restart " },
    { type: "bold", text: "caddy" },
    { type: "text", text: " on " },
    { type: "code", text: "my_host_name" },
  ]);

  assert.equal(blocks[2].type, "task");
  assert.equal(blocks[2].checked, true);
  assert.equal(blocks[2].line, 3);
  assert.deepEqual(blocks[2].tokens, [
    { type: "text", text: "Check " },
    { type: "italic", text: "backups" },
    { type: "text", text: " and " },
    { type: "bold", text: "alerts" },
  ]);

  assert.equal(blocks[3].type, "bullet");
  assert.equal(blocks[3].line, 4);
  assert.deepEqual(blocks[3].tokens, [
    { type: "text", text: "Plain bullet with " },
    { type: "italic", text: "italic" },
    { type: "text", text: " word" },
  ]);

  assert.equal(blocks[4].type, "paragraph");
  assert.equal(blocks[4].line, 5);
  assert.deepEqual(blocks[4].tokens, [
    { type: "text", text: "Unclosed *star and `tick and [bracket" },
  ]);
});

test("parseMarkdownBlocks preserves snake_case identifiers and empty input", () => {
  assert.deepEqual(parseMarkdownBlocks(""), []);
  assert.deepEqual(parseMarkdownBlocks("   \n\n  "), []);

  const blocks = parseMarkdownBlocks("Check sensor_temp_1 and cpu_load_avg");
  assert.equal(blocks.length, 1);
  assert.deepEqual(blocks[0].tokens, [
    { type: "text", text: "Check sensor_temp_1 and cpu_load_avg" },
  ]);
});

test("parseMarkdownBlocks and safeMarkdownHref allow safe URLs and reject XSS schemes", () => {
  const safeUrls = [
    "https://example.com/docs",
    "http://192.168.1.10:8080/status",
    "mailto:ops@example.com",
    "/boards/homelab",
    "#section",
    "./relative",
  ];
  for (const url of safeUrls) {
    assert.equal(safeMarkdownHref(url), url);
  }

  const unsafeUrls = [
    "javascript:alert(1)",
    "JaVaScRiPt:alert(document.cookie)",
    "data:text/html,<script>alert(1)</script>",
    "vbscript:msgbox(1)",
    "file:///etc/passwd",
    "//evil.example/phish",
    "java\nscript:alert(1)",
    "java\tscript:alert(1)",
    "&#106;avascript:alert(1)",
  ];
  for (const url of unsafeUrls) {
    assert.equal(safeMarkdownHref(url), "", `expected unsafe URL rejected: ${url}`);
  }

  const blocks = parseMarkdownBlocks(
    "Open [Docs](https://example.com) or [Bad](javascript:alert(1)) or [Data](data:text/html,x) or [Rel](/b/home)",
  );
  assert.equal(blocks.length, 1);
  const links = blocks[0].tokens.filter((t) => t.type === "link");
  assert.deepEqual(links, [
    { type: "link", text: "Docs", href: "https://example.com" },
    { type: "link", text: "Rel", href: "/b/home" },
  ]);
  const fullText = blocks[0].tokens.map((t) => t.text).join("");
  assert.equal(fullText, "Open Docs or Bad or Data or Rel");
});

test("toggleTaskLine flips exact line and preserves indentation and CRLF", () => {
  const src = "# Todo\r\n  - [ ] First\r\n  * [X] Second\r\nPlain line";
  const toggledFirst = toggleTaskLine(src, 1);
  assert.equal(toggledFirst, "# Todo\r\n  - [x] First\r\n  * [X] Second\r\nPlain line");

  const toggledSecond = toggleTaskLine(toggledFirst, 2);
  assert.equal(toggledSecond, "# Todo\r\n  - [x] First\r\n  * [ ] Second\r\nPlain line");

  // Non-task and out-of-bounds lines remain untouched
  assert.equal(toggleTaskLine(src, 0), src);
  assert.equal(toggleTaskLine(src, 3), src);
  assert.equal(toggleTaskLine(src, -1), src);
  assert.equal(toggleTaskLine(src, 99), src);
});

test("utf8ByteLength counts multi-byte UTF-8 characters accurately", () => {
  assert.equal(utf8ByteLength(""), 0);
  assert.equal(utf8ByteLength("hello"), 5);
  assert.equal(utf8ByteLength("čau"), 4);
  assert.equal(utf8ByteLength("🚀"), 4);
});

test("formatClockZone formats valid IANA zones in 24h/12h and catches invalid timezones", () => {
  const utcMidnight = new Date("2026-12-07T00:05:09Z");

  const utc24 = formatClockZone(utcMidnight, "UTC", "24h", false);
  assert.equal(utc24.invalid, undefined);
  assert.equal(utc24.time, "00:05");
  assert.match(utc24.date, /Dec\s+7/);

  const utc24Sec = formatClockZone(utcMidnight, "UTC", "24h", true);
  assert.equal(utc24Sec.time, "00:05:09");

  const prague24 = formatClockZone(utcMidnight, "Europe/Prague", "24h", false);
  assert.equal(prague24.invalid, undefined);
  assert.equal(prague24.time, "01:05");

  const ny12 = formatClockZone(utcMidnight, "America/New_York", "12h", false);
  assert.equal(ny12.invalid, undefined);
  assert.match(ny12.time, /07:05\s*PM/i);

  const local = formatClockZone(utcMidnight, undefined, "24h", false);
  assert.equal(local.invalid, undefined);
  assert.ok(local.time.length >= 4);

  const badTz = formatClockZone(utcMidnight, "Mars/Olympus", "24h", false);
  assert.equal(badTz.invalid, true);
  assert.equal(badTz.date, "Invalid timezone");

  const badDate = formatClockZone(new Date("not-a-date"), "UTC", "24h", false);
  assert.equal(badDate.invalid, true);
});

test("formatCountdown handles future, <1m, past, and invalid target dates", () => {
  const now = new Date("2026-12-07T12:00:00Z");

  assert.deepEqual(formatCountdown(now, "2026-12-10T17:30:00Z"), {
    text: "3d 5h",
    past: false,
  });
  assert.deepEqual(formatCountdown(now, "2026-12-07T15:42:00Z"), {
    text: "3h 42m",
    past: false,
  });
  assert.deepEqual(formatCountdown(now, "2026-12-07T12:45:00Z"), {
    text: "0h 45m",
    past: false,
  });
  assert.deepEqual(formatCountdown(now, "2026-12-07T12:00:30Z"), {
    text: "< 1m",
    past: false,
  });

  assert.deepEqual(formatCountdown(now, "2026-12-07T12:00:00Z"), {
    text: "Passed",
    past: true,
  });
  assert.deepEqual(formatCountdown(now, "2026-12-07T08:00:00Z"), {
    text: "Passed",
    past: true,
  });
  assert.deepEqual(formatCountdown(now, "2026-12-05T10:00:00Z"), {
    text: "2d ago",
    past: true,
  });

  assert.deepEqual(formatCountdown(now, ""), {
    text: "Invalid date",
    past: false,
    invalid: true,
  });
  assert.deepEqual(formatCountdown(now, "not-a-date"), {
    text: "Invalid date",
    past: false,
    invalid: true,
  });
  assert.deepEqual(formatCountdown(now, "2026-99-99"), {
    text: "Invalid date",
    past: false,
    invalid: true,
  });
});
