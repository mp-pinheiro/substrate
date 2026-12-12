type Edge = { line: number; target: string; image: boolean };

type Coverage = { line: number; form: string };

export type ParsedMarkdown = { anchors: Set<string>; edges: Edge[]; coverage: Coverage[]; uncertainAnchors: boolean };

const atxHeading = /^ {0,3}#{1,6}(?:[ \t]+|$)(.*)$/;
const blockTags = new Set(("address article aside base basefont blockquote body caption center col colgroup dd details dialog " +
  "dir div dl dt fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe " +
  "legend li link main menu menuitem nav noframes ol optgroup option p param search section summary table tbody td " +
  "tfoot th thead title tr track ul wbr").split(" "));
const standaloneTag = /^ {0,3}(?:<\/[A-Za-z][A-Za-z0-9-]*[ \t]*>|<[A-Za-z][A-Za-z0-9-]*(?:[ \t]+[A-Za-z_:][\w.:-]*(?:[ \t]*=[ \t]*(?:"[^"]*"|'[^']*'|[^ \t"'`=<>]+))?)*[ \t]*\/?>)[ \t]*$/;

function tagAngle(text: string, from: number, quote = "") {
  for (let i = from; i < text.length; i++) {
    const char = text[i];
    if (quote) {
      if (char === quote) quote = "";
      else if (char === "\\") i++;
    } else if (char === "\"" || char === "'") quote = char;
    else if (char === ">") return { at: i, quote };
  }
  return { at: -1, quote };
}

function escaped(text: string, offset: number): boolean {
  let start = offset;
  while (start > 0 && text[start - 1] === "\\") start--;
  return (offset - start) % 2 !== 0;
}

function unescapeMarkdown(text: string): string {
  return text.replace(/\\([!-/:-@\[-`{-~])/g, "$1");
}

function codeSpans(text: string): Map<number, number> {
  const ticks = Array.from(text.matchAll(/`+/g));
  const next = new Map<number, number>();
  const closer = new Map<number, number>();
  for (let i = ticks.length - 1; i >= 0; i--) {
    const size = ticks[i][0].length;
    const j = next.get(size);
    if (j !== undefined) closer.set(i, j);
    next.set(size, i);
  }
  const spans = new Map<number, number>();
  for (let i = 0; i < ticks.length; i++) {
    const j = closer.get(i);
    const start = ticks[i].index;
    if (j === undefined || escaped(text, start)) continue;
    spans.set(start, ticks[j].index + ticks[j][0].length);
    i = j;
  }
  return spans;
}

function bracketPairs(text: string): Map<number, number> {
  const pairs = new Map<number, number>();
  const opens: number[] = [];
  for (let i = 0; i < text.length; i++) {
    if (text[i] === "\\" && /[!-/:-@\[-`{-~]/.test(text[i + 1] ?? "")) i++;
    else if (text[i] === "[") opens.push(i);
    else if (text[i] === "]" && opens.length > 0) pairs.set(opens.pop()!, i);
  }
  return pairs;
}

function destination(text: string, start: number): { value: string; end: number } | undefined {
  if (text[start] === "<") {
    for (let i = start + 1; i < text.length; i++) {
      if (text[i] === "\\") i++;
      else if (text[i] === "<") return;
      else if (text[i] === ">") return { value: text.slice(start + 1, i), end: i + 1 };
    }
    return;
  }
  let depth = 0;
  let end = start;
  for (; end < text.length; end++) {
    const ch = text[end];
    if (/\s/u.test(ch)) break;
    if (ch === "\\" && /[!-/:-@\[-`{-~]/.test(text[end + 1] ?? "")) end++;
    else if (ch === "(") depth++;
    else if (ch === ")") {
      if (depth === 0) break;
      depth--;
    }
  }
  if (depth === 0) return { value: text.slice(start, end), end };
}

function linkEnd(text: string, end: number, inline: boolean): number {
  const whitespace = /^[ \t]*/.exec(text.slice(end))![0].length;
  end += whitespace;
  if (whitespace > 0 && /["'(]/.test(text[end] ?? "")) {
    const mark = text[end] === "(" ? ")" : text[end];
    end++;
    while (end < text.length && text[end] !== mark) {
      if (text[end] === "\\") end++;
      end++;
    }
    if (end === text.length) return -1;
    end++;
    end += /^[ \t]*/.exec(text.slice(end))![0].length;
  }
  return inline ? (text[end] === ")" ? end + 1 : -1) : (end === text.length ? end : -1);
}

function refKey(label: string): string {
  return label.trim().replace(/\s+/gu, " ").toUpperCase().toLowerCase();
}

function headingText(text: string): string {
  const spans = codeSpans(text);
  const pairs = bracketPairs(text);
  const output: string[] = [];
  for (let i = 0; i < text.length; i++) {
    const end = spans.get(i);
    if (end !== undefined) {
      const length = /^`+/.exec(text.slice(i))![0].length;
      output.push(text.slice(i + length, end - length).replace(/^ (.*\S.*) $/, "$1"));
      i = end - 1;
    } else if (text[i] === "\\" && /[!-/:-@\[-`{-~]/.test(text[i + 1] ?? "")) {
      output.push(text[++i]);
    } else if (text[i] === "[") {
      const close = pairs.get(i);
      if (close === undefined) continue;
      output.push(text.slice(i + 1, close));
      i = close;
      if (text[i + 1] === "(") {
        const start = i + 2 + /^[ \t]*/.exec(text.slice(i + 2))![0].length;
        const dest = destination(text, start);
        const next = dest === undefined ? -1 : linkEnd(text, dest.end, true);
        if (next >= 0) i = next - 1;
      } else if (text[i + 1] === "[") {
        const ref = pairs.get(i + 1);
        if (ref !== undefined) i = ref;
      }
    } else if (text[i] !== "*" && text[i] !== "~") {
      const html = text[i] === "<" ? /^<\/?[A-Za-z][^>]*>/.exec(text.slice(i)) : null;
      if (html) i += html[0].length - 1;
      else output.push(text[i]);
    }
  }
  return output.join("").replace(/(?<![\p{L}\p{N}_])_{1,3}(\S(?:.*?\S)?)_{1,3}(?![\p{L}\p{N}_])/gu, "$1");
}

export function parseMarkdown(source: string): ParsedMarkdown {
  const anchors = new Set<string>();
  const suffixes = new Map<string, number>();
  const edges: Edge[] = [];
  const coverage: Coverage[] = [];
  const refs = new Map<string, string>();
  const body: string[] = [];
  let fence: { marker: string; quotes: number; indent: number } | undefined;
  let listIndent = 0;
  let previousQuotes = 0;
  let indentedCode = false;
  let comment = false;
  let htmlBlock: { until: string; quotes: number; indent: number; openingQuote?: string } | undefined;
  let uncertainAnchors = false;
  const cover = (line: number, form: string) => coverage.push({ line, form });
  const lines = source.replace(/^\uFEFF/, "").split(/\r?\n/);
  for (let index = 0; index < lines.length; index++) {
    const line = index + 1;
    const quote = /^(?: {0,3}>[ \t]?)+/.exec(lines[index])?.[0] ?? "";
    let text = lines[index].slice(quote.length);
    const quotes = quote.replaceAll(/[^>]/g, "").length;
    const previous = body[index - 1] ?? "";
    const startsBlock = !previous.trim() || atxHeading.test(previous);
    body.push("");
    const indent = /^ */.exec(text)![0].length;
    if (fence && (quotes !== fence.quotes || (text.trim() && indent < fence.indent))) fence = undefined;
    if (htmlBlock && (quotes !== htmlBlock.quotes || (text.trim() && indent < htmlBlock.indent))) htmlBlock = undefined;
    if (quotes !== previousQuotes || (text.trim() && indent < listIndent)) listIndent = 0;
    previousQuotes = quotes;
    if (listIndent && indent >= listIndent) text = text.slice(listIndent);
    if (htmlBlock !== undefined) {
      if (htmlBlock.openingQuote !== undefined) {
        const end = tagAngle(text, 0, htmlBlock.openingQuote);
        if (end.at < 0) {
          htmlBlock.openingQuote = end.quote;
          continue;
        }
        htmlBlock.openingQuote = undefined;
        if (text[end.at - 1] === "/") {
          htmlBlock = undefined;
          continue;
        }
      }
      if (htmlBlock.until ? text.toLowerCase().includes(htmlBlock.until) : !text.trim()) htmlBlock = undefined;
      continue;
    }
    let listItem = false;
    if (!fence) {
      let list;
      while ((list = /^ {0,3}(?:[-+*]|\d{1,9}[.)]) {1,4}(?=\S)/.exec(text))) {
        listItem = true;
        listIndent += list[0].length;
        text = text.slice(list[0].length);
      }
    }
    const marker = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(text);
    if (fence !== undefined) {
      if (marker && marker[1][0] === fence.marker[0] && marker[1].length >= fence.marker.length && !marker[2].trim()) fence = undefined;
      continue;
    }
    if (!comment && marker && (marker[1][0] === "~" || !marker[2].includes("`"))) {
      fence = { marker: marker[1], quotes, indent: listIndent };
      continue;
    }
    const declaration = !comment && /^ {0,3}(<!\[CDATA\[|<\?|<![A-Z]+(?=[ \t]|$))/.exec(text);
    if (declaration) {
      const until = declaration[1] === "<![CDATA[" ? "]]>" : declaration[1] === "<?" ? "?>" : ">";
      cover(line, "raw HTML block");
      if (!text.includes(until, declaration[0].length)) htmlBlock = { until, quotes, indent: listIndent };
      continue;
    }
    const raw = /^ {0,3}<(\/?)([A-Za-z][\w.:_-]*)(?=[\s/>]|$)/.exec(text);
    if (!comment && raw) {
      const tag = raw[2].toLowerCase();
      if (/^(?:script|style|pre|textarea)$/.test(tag) && !raw[1]) {
        cover(line, "raw HTML block");
        if (/\s(?:id|name)\s*=/i.test(text)) uncertainAnchors = true;
        const until = `</${tag}>`;
        if (!text.toLowerCase().includes(until)) htmlBlock = { until, quotes, indent: listIndent };
        continue;
      }
      const flow = blockTags.has(tag);
      const component = !flow && /^[A-Z]/.test(raw[2]) && raw[2] !== raw[2].toUpperCase();
      if (flow || (!component && (startsBlock || listItem) && standaloneTag.test(text))) {
        cover(line, "raw HTML block");
        uncertainAnchors = true;
        htmlBlock = { until: "", quotes, indent: listIndent };
        continue;
      }
      if (component) {
        cover(line, "MDX or JSX");
        uncertainAnchors = true;
        const until = `</${tag}>`;
        if (!raw[1] && !text.toLowerCase().includes(until)) {
          const end = tagAngle(text, raw[0].length);
          if (end.at < 0 || text[end.at - 1] !== "/") {
            htmlBlock = { until, quotes, indent: listIndent, openingQuote: end.at < 0 ? end.quote : undefined };
          }
        }
        continue;
      }
    }
    if (comment) {
      const close = text.indexOf("-->");
      if (close < 0) continue;
      text = text.slice(close + 3);
      comment = false;
    }
    if (/^(?: {4}|\t)/.test(text) && (indentedCode || index === 0 || !body[index - 1].trim())) {
      indentedCode = true;
      continue;
    }
    if (text.trim()) indentedCode = false;
    if (/^\s*(?:import\s+[\w{*].*\sfrom\s+["']|export\s+(?:default|const|function|class)\b|\{[^{#.\s])/.test(text)) {
      cover(line, "MDX or JSX");
      uncertainAnchors = true;
      continue;
    }
    if (/^\s*(?:\{\{\s*(?:<|%|include\b)|\{%\s*(?:include|render)\b|!INCLUDE\b|:::include\b|@include\b)/i.test(text)) {
      cover(line, "renderer include directive");
      uncertainAnchors = true;
      continue;
    }
    const def = (startsBlock || listItem) && /^ {0,3}\[([^\[\]]+)\]:[ \t]*/.exec(text);
    if (def) {
      if (def[1].startsWith("^")) cover(line, "renderer footnote");
      else {
        const target = destination(text, def[0].length);
        const key = refKey(def[1]);
        if (!target?.value || linkEnd(text, target.end, false) < 0) cover(line, "reference definition outside the supported syntax");
        else if (!refs.has(key)) refs.set(key, unescapeMarkdown(target.value));
      }
      continue;
    }
    const heading = atxHeading.exec(text);
    if (heading) {
      const content = heading[1].replace(/(?:^|[ \t]+)#+[ \t]*$/, "").trim();
      if (/&(?:#\w+|[a-z]+);|\{[#.]|\[\[|<[^>]*\bid\s*=/i.test(content)) {
        cover(line, "heading fragment outside the supported syntax");
        uncertainAnchors = true;
      } else {
        const base = headingText(content).toLowerCase().replace(/[^\p{L}\p{M}\p{N}\p{Pc}\- ]/gu, "").replaceAll(" ", "-");
        let slug = base;
        if (anchors.has(slug)) {
          let n = suffixes.get(base) ?? 1;
          while (anchors.has(`${base}-${n}`)) n++;
          slug = `${base}-${n}`;
          suffixes.set(base, n + 1);
        }
        anchors.add(slug);
      }
    } else if (/^ {0,3}(?:=+|-+)\s*$/.test(text) && !startsBlock) {
      cover(line, "setext heading");
      uncertainAnchors = true;
    }
    const start = text.indexOf("<!--");
    if (start >= 0 && !Array.from(codeSpans(text)).some(([from, to]) => from < start && start < to)) {
      const end = text.indexOf("-->", start + 4);
      if (end < 0) {
        text = text.slice(0, start);
        comment = true;
      }
    }
    body[index] = text;
  }

  for (let i = 0; i < body.length;) {
    if (body[i].trim() === "") { i++; continue; }
    const start = i++;
    const heading = atxHeading.test(body[start]);
    while (!heading && i < body.length && body[i].trim() && !atxHeading.test(body[i])) i++;
    const block = body.slice(start, i).join("\n");
    const masked = block.split("");
    for (const [from, to] of codeSpans(block)) {
      for (let at = from; at < to; at++) if (masked[at] !== "\n") masked[at] = "\u0001";
    }
    for (const [offset, text] of masked.join("").split("\n").entries()) {
      const line = start + offset + 1;
      const original = body[line - 1];
      const pairs = bracketPairs(text);
      let labelEnd = -1;
      let resume = -1;
      for (let j = 0; j < text.length; j++) {
        if (j === labelEnd) {
          j = resume;
          labelEnd = -1;
          continue;
        }
        if (text[j] === "\\" && /[!-/:-@\[-`{-~]/.test(text[j + 1] ?? "")) { j++; continue; }
        if (text.startsWith("<!--", j)) {
          const end = text.indexOf("-->", j + 4);
          if (end < 0) break;
          j = end + 2;
          continue;
        }
        if (text[j] === "<") {
          const raw = /^<\/?[a-z][\w:-]*(?=[\s/>])(?:"[^"]*"|'[^']*'|[^'">])*>/i.exec(text.slice(j));
          if (raw) {
            const id = /\s(?:id|name)\s*=/i.test(raw[0]);
            if (id) uncertainAnchors = true;
            if (/^<\/?[A-Z][a-zA-Z0-9.:-]*[a-z]/.test(raw[0])) cover(line, "MDX or JSX");
            else if (id || /^<\/?(?:a|img)(?=[\s/>])/i.test(raw[0])) cover(line, "raw HTML link, image or anchor");
            j += raw[0].length - 1;
            continue;
          }
        }
        if (/^(?:\{\{\s*(?:<|%|include\b)|\{%\s*(?:include|render)\b)/i.test(text.slice(j, j + 32))) {
          cover(line, "renderer include directive");
          uncertainAnchors = true;
          const end = text.indexOf("}", j + 2);
          if (end >= 0) j = end;
          continue;
        }
        if (text.startsWith("{#", j) || text.startsWith("{.", j)) {
          cover(line, "renderer attribute");
          uncertainAnchors = true;
          const end = text.indexOf("}", j + 2);
          if (end >= 0) j = end;
          continue;
        }
        if (text[j] !== "[") continue;
        if (text.startsWith("[[", j) || text.startsWith("[^", j)) {
          const wiki = text.startsWith("[[", j);
          cover(line, wiki ? "wiki link" : "renderer footnote");
          const end = text.indexOf(wiki ? "]]" : "]", j + 2);
          if (end < 0) break;
          j = end + (wiki ? 1 : 0);
          continue;
        }
        const close = pairs.get(j);
        if (close === undefined) continue;
        const image = text[j - 1] === "!" && !escaped(text, j - 1);
        if (labelEnd >= 0 && (!image || close >= labelEnd)) continue;
        if (text[close + 1] === "(") {
          const destStart = close + 2 + /^[ \t]*/.exec(text.slice(close + 2))![0].length;
          const dest = destination(text, destStart);
          const end = dest === undefined ? -1 : linkEnd(text, dest.end, true);
          if (dest !== undefined && end >= 0 && !dest.value.includes("\u0001")) {
            edges.push({ line, target: unescapeMarkdown(dest.value), image });
            if (!image && labelEnd < 0 && text.slice(j + 1, close).includes("![")) {
              labelEnd = close;
              resume = end - 1;
            } else j = end - 1;
            continue;
          }
          cover(line, "inline link outside the supported syntax");
          j = close;
          continue;
        }
        let label = original.slice(j + 1, close);
        let end = close;
        if (text[close + 1] === "[") {
          const refEnd = pairs.get(close + 1);
          if (refEnd !== undefined) {
            label = original.slice(close + 2, refEnd) || label;
            end = refEnd;
          }
        }
        const target = refs.get(refKey(label));
        if (target !== undefined) {
          edges.push({ line, target, image });
          if (!image && labelEnd < 0 && text.slice(j + 1, close).includes("![")) {
            labelEnd = close;
            resume = end;
          } else j = end;
        } else if (end !== close) {
          cover(line, "unresolved reference notation");
          j = end;
        }
      }
    }
  }
  return { anchors, edges, coverage, uncertainAnchors };
}
