// fakeDom is the smallest document react-dom/client needs to render a few
// elements and run their effects in Node: elements, text, attributes and
// focus. It lays out nothing and dispatches no events; a test calls a
// handler through the props React keeps on the element.

export class FakeNode {
  nodeType: number;
  nodeName: string;
  ownerDocument: FakeDocument;
  parentNode: FakeNode | null = null;
  childNodes: FakeNode[] = [];
  nodeValue: string | null = null;
  constructor(doc: FakeDocument | null, nodeType: number, nodeName: string) {
    this.ownerDocument = doc as FakeDocument;
    this.nodeType = nodeType;
    this.nodeName = nodeName;
  }
  get firstChild() {
    return this.childNodes[0] ?? null;
  }
  get lastChild() {
    return this.childNodes[this.childNodes.length - 1] ?? null;
  }
  get nextSibling(): FakeNode | null {
    const p = this.parentNode;
    return p ? (p.childNodes[p.childNodes.indexOf(this) + 1] ?? null) : null;
  }
  appendChild(c: FakeNode) {
    c.parentNode?.removeChild(c);
    c.parentNode = this;
    this.childNodes.push(c);
    return c;
  }
  insertBefore(c: FakeNode, before: FakeNode | null) {
    if (before === null) return this.appendChild(c);
    c.parentNode?.removeChild(c);
    c.parentNode = this;
    this.childNodes.splice(this.childNodes.indexOf(before), 0, c);
    return c;
  }
  removeChild(c: FakeNode) {
    const i = this.childNodes.indexOf(c);
    if (i < 0) throw new Error("not a child");
    this.childNodes.splice(i, 1);
    c.parentNode = null;
    return c;
  }
  contains(n: FakeNode | null): boolean {
    for (let x = n; x; x = x.parentNode) if (x === this) return true;
    return false;
  }
  get textContent(): string {
    return this.nodeType === 3 ? (this.nodeValue ?? "") : this.childNodes.map((c) => c.textContent).join("");
  }
  set textContent(v: string) {
    if (this.nodeType === 3) {
      this.nodeValue = v;
      return;
    }
    for (const c of this.childNodes) c.parentNode = null;
    this.childNodes = [];
    if (v !== "") this.appendChild(this.ownerDocument.createTextNode(v));
  }
  addEventListener() {}
  removeEventListener() {}
}

export class FakeElement extends FakeNode {
  attributes = new Map<string, string>();
  style: { [k: string]: string } = {};
  namespaceURI = "http://www.w3.org/1999/xhtml";
  constructor(doc: FakeDocument, tag: string) {
    super(doc, 1, tag.toUpperCase());
  }
  get tagName() {
    return this.nodeName;
  }
  get className() {
    return this.attributes.get("class") ?? "";
  }
  set className(v: string) {
    this.attributes.set("class", v);
  }
  setAttribute(k: string, v: unknown) {
    this.attributes.set(k, String(v));
  }
  getAttribute(k: string) {
    return this.attributes.get(k) ?? null;
  }
  hasAttribute(k: string) {
    return this.attributes.has(k);
  }
  removeAttribute(k: string) {
    this.attributes.delete(k);
  }
  focus() {
    this.ownerDocument.activeElement = this;
  }
  blur() {
    if (this.ownerDocument.activeElement === this) this.ownerDocument.activeElement = this.ownerDocument.body;
  }
}

export class FakeDocument extends FakeNode {
  documentElement: FakeElement;
  body: FakeElement;
  activeElement: FakeElement;
  defaultView: unknown = null;
  constructor() {
    super(null, 9, "#document");
    this.ownerDocument = this;
    this.documentElement = this.appendChild(new FakeElement(this, "html")) as FakeElement;
    this.body = this.documentElement.appendChild(new FakeElement(this, "body")) as FakeElement;
    this.activeElement = this.body;
  }
  createElement(tag: string) {
    return new FakeElement(this, tag);
  }
  createElementNS(_ns: string, tag: string) {
    return new FakeElement(this, tag);
  }
  createTextNode(text: string) {
    const n = new FakeNode(this, 3, "#text");
    n.nodeValue = text;
    return n;
  }
}

// installFakeDom puts a fake window and document in globalThis, with the
// language and storage the page's catalog reads, and returns the document
// and a function that puts the old globals back.
export function installFakeDom(): { document: FakeDocument; restore: () => void } {
  const doc = new FakeDocument();
  const location = { origin: "http://localhost", search: "?lang=en", pathname: "/", href: "http://localhost/?lang=en" };
  const win = {
    document: doc,
    location,
    navigator: { languages: ["en"], language: "en", userAgent: "hataori fake dom", platform: "Linux" },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    HTMLIFrameElement: class {},
    addEventListener() {},
    removeEventListener() {},
  };
  doc.defaultView = win;
  const names = ["window", "document", "location", "navigator", "localStorage", "self", "HTMLIFrameElement"] as const;
  const before = new Map<string, PropertyDescriptor | undefined>();
  for (const name of names) before.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  const values: { [k: string]: unknown } = { window: win, document: doc, location, navigator: win.navigator, localStorage: win.localStorage, self: win, HTMLIFrameElement: win.HTMLIFrameElement };
  for (const name of names) Object.defineProperty(globalThis, name, { configurable: true, writable: true, value: values[name] });
  return {
    document: doc,
    restore() {
      for (const [name, old] of before) {
        if (old) Object.defineProperty(globalThis, name, old);
        else Reflect.deleteProperty(globalThis, name);
      }
    },
  };
}

// find is the first element under n, n included, for which want holds.
export function find(n: FakeNode, want: (e: FakeElement) => boolean): FakeElement | null {
  if (n instanceof FakeElement && want(n)) return n;
  for (const c of n.childNodes) {
    const f = find(c, want);
    if (f) return f;
  }
  return null;
}

// props are the props React rendered e with.
export function props(e: FakeElement): { [k: string]: unknown } {
  const k = Object.keys(e).find((k) => k.startsWith("__reactProps$"));
  if (!k) throw new Error("not rendered by React");
  return (e as unknown as { [k: string]: { [k: string]: unknown } })[k];
}
