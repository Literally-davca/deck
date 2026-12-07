export type MarkdownInlineToken =
  | { type: "text"; text: string }
  | { type: "bold"; text: string }
  | { type: "italic"; text: string }
  | { type: "code"; text: string }
  | { type: "link"; text: string; href: string };

export type MarkdownBlock =
  | { type: "heading"; level: number; line: number; tokens: MarkdownInlineToken[] }
  | { type: "task"; checked: boolean; line: number; tokens: MarkdownInlineToken[] }
  | { type: "bullet"; line: number; tokens: MarkdownInlineToken[] }
  | { type: "paragraph"; line: number; tokens: MarkdownInlineToken[] };

const textEncoder = new TextEncoder();

export function utf8ByteLength(src: string): number {
  return textEncoder.encode(src).length;
}

/**
 * Matches api.ts safeHref semantics without creating a runtime import cycle or
 * .ts extension mismatch under Node strip-types vs bundler TypeScript.
 * Rejects protocol-relative `//`, control chars, and non-(http|https|mailto) schemes.
 */
export function safeMarkdownHref(raw?: string): string {
  if (!raw) return "";
  for (let i = 0; i < raw.length; i++) {
    const code = raw.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return "";
  }
  const trimmed = raw.trim();
  if (!trimmed || trimmed.startsWith("//")) return "";
  if (trimmed.startsWith("/") || trimmed.startsWith("#") || trimmed.startsWith("./")) {
    return trimmed;
  }
  const schemeMatch = trimmed.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):/);
  if (schemeMatch) {
    const scheme = schemeMatch[1].toLowerCase();
    return scheme === "http" || scheme === "https" || scheme === "mailto" ? trimmed : "";
  }
  return trimmed.includes(":") ? "" : trimmed;
}

function pushText(tokens: MarkdownInlineToken[], text: string): void {
  if (!text) return;
  const last = tokens[tokens.length - 1];
  if (last && last.type === "text") {
    last.text += text;
  } else {
    tokens.push({ type: "text", text });
  }
}

export function parseInlineTokens(src: string): MarkdownInlineToken[] {
  const tokens: MarkdownInlineToken[] = [];
  let buf = "";
  let i = 0;

  const flush = () => {
    if (buf) {
      pushText(tokens, buf);
      buf = "";
    }
  };

  while (i < src.length) {
    const ch = src[i];

    // Backslash escape for punctuation
    if (ch === "\\" && i + 1 < src.length) {
      buf += src[i + 1];
      i += 2;
      continue;
    }

    // Inline code: `...`
    if (ch === "`") {
      const end = src.indexOf("`", i + 1);
      if (end > i + 1) {
        flush();
        tokens.push({ type: "code", text: src.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }

    // Link: [label](url) — allows one level of balanced parentheses in URLs such as javascript:alert(1)
    if (ch === "[") {
      const linkMatch = src.slice(i).match(/^\[([^\]]+)\]\(((?:[^()\n]+|\([^()\n]*\))+)\)/);
      if (linkMatch) {
        const label = linkMatch[1];
        const href = safeMarkdownHref(linkMatch[2]);
        flush();
        if (href) {
          tokens.push({ type: "link", text: label, href });
        } else {
          pushText(tokens, label);
        }
        i += linkMatch[0].length;
        continue;
      }
    }

    // Bold: **...** or __...__
    if (src.startsWith("**", i)) {
      const end = src.indexOf("**", i + 2);
      if (end > i + 2 && src[i + 2] !== " " && src[end - 1] !== " ") {
        flush();
        tokens.push({ type: "bold", text: src.slice(i + 2, end) });
        i = end + 2;
        continue;
      }
    }
    if (src.startsWith("__", i) && (i === 0 || /[\s(]/.test(src[i - 1]))) {
      const end = src.indexOf("__", i + 2);
      if (
        end > i + 2 &&
        src[i + 2] !== " " &&
        src[end - 1] !== " " &&
        (end + 2 === src.length || /[\s.,;:!?)]/.test(src[end + 2]))
      ) {
        flush();
        tokens.push({ type: "bold", text: src.slice(i + 2, end) });
        i = end + 2;
        continue;
      }
    }

    // Italic: *...* or _..._ (word-boundary guarded so snake_case stays intact)
    if (ch === "*" && src[i + 1] !== "*" && i + 1 < src.length && src[i + 1] !== " ") {
      const end = src.indexOf("*", i + 1);
      if (end > i + 1 && src[end - 1] !== " ") {
        flush();
        tokens.push({ type: "italic", text: src.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }
    if (ch === "_" && src[i + 1] !== "_" && (i === 0 || /[\s(]/.test(src[i - 1]))) {
      const end = src.indexOf("_", i + 1);
      if (
        end > i + 1 &&
        src[i + 1] !== " " &&
        src[end - 1] !== " " &&
        (end + 1 === src.length || /[\s.,;:!?)]/.test(src[end + 1]))
      ) {
        flush();
        tokens.push({ type: "italic", text: src.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }

    buf += ch;
    i++;
  }

  flush();
  return tokens;
}

export function parseMarkdownBlocks(src: string): MarkdownBlock[] {
  if (!src) return [];
  const rawLines = src.split("\n");
  const blocks: MarkdownBlock[] = [];

  for (let i = 0; i < rawLines.length; i++) {
    const line = rawLines[i].replace(/\r$/, "");
    if (!line.trim()) continue;

    const headingMatch = line.match(/^(#{1,6})\s+(.*)$/);
    if (headingMatch) {
      blocks.push({
        type: "heading",
        level: headingMatch[1].length,
        line: i,
        tokens: parseInlineTokens(headingMatch[2].trim()),
      });
      continue;
    }

    const taskMatch = line.match(/^\s*[-*]\s+\[([ xX])\](?:\s+(.*))?$/);
    if (taskMatch) {
      blocks.push({
        type: "task",
        checked: taskMatch[1].toLowerCase() === "x",
        line: i,
        tokens: parseInlineTokens(taskMatch[2] ?? ""),
      });
      continue;
    }

    const bulletMatch = line.match(/^\s*[-*]\s+(.*)$/);
    if (bulletMatch) {
      blocks.push({
        type: "bullet",
        line: i,
        tokens: parseInlineTokens(bulletMatch[1]),
      });
      continue;
    }

    blocks.push({
      type: "paragraph",
      line: i,
      tokens: parseInlineTokens(line),
    });
  }

  return blocks;
}

export function toggleTaskLine(src: string, lineIdx: number): string {
  if (!Number.isInteger(lineIdx) || lineIdx < 0) return src;
  const lines = src.split("\n");
  if (lineIdx >= lines.length) return src;
  const m = lines[lineIdx].match(/^(\s*[-*]\s+\[)([ xX])(\])([\s\S]*)$/);
  if (!m) return src;
  const nextMark = m[2] === " " ? "x" : " ";
  lines[lineIdx] = `${m[1]}${nextMark}${m[3]}${m[4]}`;
  return lines.join("\n");
}
