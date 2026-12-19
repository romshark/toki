// Static highlighting of ICU messages, shared by <toki-editor> and <toki-icu>.

import { icuTokenizer } from "./icu-mode";

// TOKEN_CSS colors the tokens and marks the non-breaking spaces
// that highlightLine writes. The color of brackets is the text's.
export const TOKEN_CSS = [
  ".tok-keyword{color:#ac4142}",
  ".tok-atom,.tok-number{color:#aa759f}",
  ".tok-string{color:#f4bf75}",
  ".tok-variableName{color:#90a959}",
  ".tok-operator{color:#d28445}",
  ".cm-whitespace{position:relative}",
  '.cm-nbsp::before{content:"\\2423";position:absolute;inset:0;',
  "display:flex;align-items:center;justify-content:center;",
  "color:var(--border,oklch(0 0 0/0.2));pointer-events:none}",
].join("\n");

const tokenClasses: Record<string, string> = {
  string: "tok-string",
  bracket: "tok-bracket",
  variableName: "tok-variableName",
  keyword: "tok-keyword",
  atom: "tok-atom",
  number: "tok-number",
  operator: "tok-operator",
};

interface SimpleStreamLike {
  string: string;
  pos: number;
  start: number;
  eol(): boolean;
  peek(): string | undefined;
  next(): string | undefined;
  eat(match: string | RegExp | ((ch: string) => boolean)): string | undefined;
  eatWhile(match: string | RegExp | ((ch: string) => boolean)): boolean;
  eatSpace(): boolean;
  skipToEnd(): void;
  skipTo(ch: string): boolean;
  match(pattern: string | RegExp, consume?: boolean): string[] | boolean | null;
  current(): string;
}

class SimpleStream implements SimpleStreamLike {
  string: string;
  pos: number;
  start: number;

  constructor(line: string) {
    this.string = line;
    this.pos = 0;
    this.start = 0;
  }
  eol() { return this.pos >= this.string.length; }
  peek() { return this.string.charAt(this.pos) || undefined; }
  next() {
    if (this.pos < this.string.length) return this.string.charAt(this.pos++);
  }
  eat(match: string | RegExp | ((ch: string) => boolean)) {
    const ch = this.string.charAt(this.pos);
    let ok: boolean;
    if (typeof match === "string") ok = ch === match;
    else if (match instanceof RegExp) ok = match.test(ch);
    else ok = !!ch && match(ch);
    if (ok) { this.pos++; return ch; }
  }
  eatWhile(match: string | RegExp | ((ch: string) => boolean)) {
    const start = this.pos;
    while (this.eat(match)) {}
    return this.pos > start;
  }
  eatSpace() {
    const start = this.pos;
    while (/\s/.test(this.string.charAt(this.pos))) this.pos++;
    return this.pos > start;
  }
  skipToEnd() { this.pos = this.string.length; }
  skipTo(ch: string) {
    const found = this.string.indexOf(ch, this.pos);
    if (found > -1) { this.pos = found; return true; }
    return false;
  }
  match(pattern: string | RegExp, consume?: boolean): string[] | boolean | null {
    if (typeof pattern === "string") {
      if (this.string.slice(this.pos, this.pos + pattern.length) === pattern) {
        if (consume !== false) this.pos += pattern.length;
        return true;
      }
      return null;
    }
    const m = this.string.slice(this.pos).match(pattern);
    if (m && m.index === 0) {
      if (consume !== false) this.pos += m[0].length;
      return m;
    }
    return null;
  }
  current() { return this.string.slice(this.start, this.pos); }
}

// The .cm-nbsp style overlays a non-breaking space with a faint mark.
// The span keeps the character itself, so lines wrap as they would without it.
export const nbspClass = "cm-whitespace cm-nbsp";
export const nbspTitle = "non-breaking space";

function nbspMark(): HTMLElement {
  const span = document.createElement("span");
  span.className = nbspClass;
  span.textContent = "\u00a0";
  span.title = nbspTitle;
  return span;
}

function appendText(parent: HTMLElement, text: string) {
  text.split("\u00a0").forEach((part, i) => {
    if (i > 0) parent.appendChild(nbspMark());
    if (part) parent.appendChild(document.createTextNode(part));
  });
}

// highlightLine appends line to parent, its tokens in spans of their classes.
// state carries the tokenizer's state from line to line of a message.
export function highlightLine(
  parent: HTMLElement,
  line: string,
  state: ReturnType<typeof icuTokenizer.startState>,
) {
  const stream = new SimpleStream(line);
  while (!stream.eol()) {
    const start = stream.pos;
    const tokenType = icuTokenizer.token(stream as any, state);
    const value = line.slice(start, stream.pos);
    if (tokenType && tokenClasses[tokenType]) {
      const span = document.createElement("span");
      span.className = tokenClasses[tokenType];
      appendText(span, value);
      parent.appendChild(span);
    } else {
      appendText(parent, value);
    }
  }
}
