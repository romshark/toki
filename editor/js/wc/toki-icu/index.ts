// TokiICU shows an ICU message inline, highlighted as <toki-editor> highlights it.
// <toki-icu value="..."></toki-icu>

import { icuTokenizer } from "../toki-editor/icu-mode";
import { TOKEN_CSS, highlightLine } from "../toki-editor/highlight";

const SHADOW_CSS = [
  ":host{font-family:var(--font-editor,monospace);white-space:pre-wrap;",
  "overflow-wrap:anywhere}",
  TOKEN_CSS,
].join("\n");

class TokiICUElement extends HTMLElement {
  static observedAttributes = ["value"];

  #content = document.createElement("span");

  constructor() {
    super();
    const style = document.createElement("style");
    style.textContent = SHADOW_CSS;
    this.attachShadow({ mode: "open" }).append(style, this.#content);
  }

  attributeChangedCallback() {
    this.#content.replaceChildren();
    const state = icuTokenizer.startState();
    (this.getAttribute("value") ?? "").split("\n").forEach((line, i) => {
      if (i > 0) this.#content.append("\n");
      highlightLine(this.#content, line, state);
    });
  }
}

customElements.define("toki-icu", TokiICUElement);
