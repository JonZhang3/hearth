// Called by the host in a document-scoped world. The page never receives a Chat capability.
function openAnnotation(config) {
  globalThis.hearthAnnotation?.close();
  const { labels, theme } = config;
  const host = document.createElement("div");
  host.style.setProperty("all", "initial", "important");
  host.style.setProperty("position", "fixed", "important");
  host.style.setProperty("inset", "0", "important");
  host.style.setProperty("pointer-events", "none", "important");
  host.style.setProperty("z-index", "2147483647", "important");
  document.documentElement.append(host);
  const root = host.attachShadow({ mode: "closed" });
  const sheet = new CSSStyleSheet();
  sheet.replaceSync(config.css);
  root.adoptedStyleSheets = [sheet];
  function node(tag, parent, cls) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    parent.append(n);
    return n;
  }
  const surface = node("div", root);
  surface.id = "surface";
  function applyTheme(values) {
    for (const [k, v] of Object.entries(values))
      surface.style.setProperty("--" + k, v);
  }
  applyTheme(theme);
  const shield = node("div", surface);
  shield.id = "shield";
  shield.tabIndex = 0;
  shield.ariaLabel = labels.select;
  const marks = node("div", surface),
    outline = node("div", surface, "outline");
  const hoverTag = node("span", outline, "element-tag");
  const card = node("section", surface, "card");
  const composer = node("div", card, "comment-row");
  const optionsToggle = button(composer, labels.adjust, "", () =>
    expandInspector(!inspectorOpen, true),
  );
  optionsToggle.className = "inspector-toggle";
  optionsToggle.setAttribute("aria-expanded", "false");
  function glyph(element, name, fallback) {
    const svg = config.icons?.[name];
    if (!svg) {
      element.textContent = fallback;
      return;
    }
    const icon = new DOMParser().parseFromString(
      svg,
      "image/svg+xml",
    ).documentElement;
    icon.setAttribute("aria-hidden", "true");
    element.replaceChildren(icon);
  }
  glyph(optionsToggle, "options", "☷");
  const comment = node("textarea", composer);
  const inspector = node("div", card, "inspector");
  inspector.id = "inspector";
  inspector.hidden = true;
  optionsToggle.setAttribute("aria-controls", inspector.id);
  const heading = node("div", inspector, "target-name");
  const adjustments = node("div", inspector, "adjustments");
  const footer = node("div", inspector, "inspector-footer");
  comment.maxLength = 16384;
  comment.placeholder = comment.ariaLabel = labels.comment;
  comment.rows = 1;
  function button(parent, label, text, click, { variant, size } = {}) {
    const b = node("button", parent);
    b.type = "button";
    if (variant) b.dataset.variant = variant;
    if (size) b.dataset.size = size;
    b.title = b.ariaLabel = label;
    b.textContent = text;
    b.onclick = (e) => {
      if (e.isTrusted) click(e);
    };
    return b;
  }
  const colorPicker = annotationColorPicker(surface, labels, node, button, glyph);
  surface.addEventListener("pointerdown", colorPicker.dismissOutside, true);
  adjustments.addEventListener("scroll", colorPicker.place, { passive: true });
  const cancel = button(footer, labels.cancel, labels.cancel, cancelSelection);
  let dockBounds;
  const abort = new AbortController();
  let snapshotMarks = null,
    preview;
  const drawing = annotationDrawing(
    surface,
    labels,
    theme,
    () => snapshotMarks !== null,
  );
  drawing.show(false);
  let probed = [];
  let targets = [],
    stored = [],
    selectionCleared = false,
    hover,
    start,
    space = false,
    frozen = false,
    withImage = false,
    capturedRects = [],
    encoded = "",
    incoming = "";
  let pendingFrame = 0,
    tracking = 0,
    active = true,
    currentPoint,
    outlinedElement,
    outlinedRect,
    rectBeforeCapture;
  let modeBeforeCapture,
    archived,
    retainedImage = false,
    forceViewportImage = false,
    drawingJSON = "";
  // Commands originate from trusted input inside the closed root. Only the
  // native browser menu has an action that sends a message.
  let listener, pendingAction;
  function notify(action) {
    if (listener) {
      const deliver = listener;
      listener = null;
      deliver(action);
    } else pendingAction = action;
  }
  const original = button(footer, labels.original, labels.original, () => {});
  original.hidden = true;
  const confirm = button(composer, labels.draft, "", () => notify("draft"), {
    variant: "primary",
    size: "icon-sm",
  });
  glyph(confirm, "confirm", "✓");
  const keep = button(footer, labels.keep, labels.keep, () => notify("keep"));
  keep.hidden = true;
  onCommentKey();
  function onCommentKey() {
    comment.onkeydown = (e) => {
      if (!e.isTrusted || e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        notify("draft");
      }
    };
  }
  const on = (obj, type, fn, options = {}) =>
    obj.addEventListener(type, fn, { ...options, signal: abort.signal });
  let inspectorOpen = false,
    panelMotion;
  function expandInspector(open, animate = false) {
    if (!open) colorPicker.close();
    const before = card.getBoundingClientRect();
    if (panelMotion) {
      panelMotion.onfinish = null;
      panelMotion.cancel();
      panelMotion = null;
    }
    inspectorOpen = open;
    inspector.inert = !open;
    inspector.hidden = !open;
    optionsToggle.setAttribute("aria-expanded", String(open));
    if (open) {
      footer.append(confirm);
      buildAdjust(targets.at(-1));
      adjustments.scrollTop = 0;
    } else {
      composer.append(confirm);
    }
    placeCard();
    const duration =
      animate && !matchMedia("(prefers-reduced-motion: reduce)").matches
        ? parseFloat(surface.style.getPropertyValue("--panel-motion"))
        : 0;
    if (!duration) {
      if (!open) adjustments.replaceChildren();
      return;
    }
    // Measure the final placement first so an edge flip moves with the card.
    const after = card.getBoundingClientRect();
    inspector.hidden = false;
    const timing = {
      duration,
      easing: surface.style.getPropertyValue("--panel-easing") || "ease-out",
    };
    panelMotion = card.animate(
      [before, after].map((r) => ({
        height: r.height + "px",
        top: r.top + "px",
      })),
      { ...timing, fill: "both" },
    );
    panelMotion.onfinish = () => {
      inspector.hidden = !inspectorOpen;
      if (!inspectorOpen) adjustments.replaceChildren();
      panelMotion.cancel();
      panelMotion = null;
      placeCard();
    };
  }
  const clean = (s, n) =>
    String(s || "")
      .replace(/\s+/g, " ")
      .trim()
      .slice(0, n);
  const round = (r) => ({
    x: Math.round(r.x),
    y: Math.round(r.y),
    width: Math.round(r.width),
    height: Math.round(r.height),
  });
  const position = (el, r) =>
    Object.assign(el.style, {
      left: r.x + "px",
      top: r.y + "px",
      width: r.width + "px",
      height: r.height + "px",
    });
  function selector(el) {
    const parts = [];
    for (
      let n = el;
      n?.nodeType === 1 && parts.length < 6;
      n = n.parentElement
    ) {
      let part = n.localName;
      if (n.id) {
        parts.unshift("#" + CSS.escape(n.id));
        break;
      }
      const test = n.getAttribute("data-testid");
      if (test) {
        parts.unshift(part + "[data-testid=" + CSS.escape(test) + "]");
        break;
      }
      if (n.parentElement) {
        const same = [...n.parentElement.children].filter(
          (v) => v.localName === part,
        );
        if (same.length > 1)
          part += ":nth-of-type(" + (same.indexOf(n) + 1) + ")";
      }
      parts.unshift(part);
    }
    return clean(parts.join(" > "), 512);
  }
  function hit(x, y) {
    shield.style.pointerEvents = "none";
    try {
      let doc = document,
        path = [],
        frames = [],
        el = doc.elementFromPoint(x, y);
      for (let depth = 0; el && depth < 16; depth++) {
        if (el.shadowRoot) {
          const child = el.shadowRoot.elementFromPoint(x, y);
          if (child && child !== el) {
            path.push(selector(el) + " (shadow)");
            el = child;
            continue;
          }
        }
        if (el.localName === "iframe" && el.contentDocument) {
          const r = el.getBoundingClientRect();
          const sx = r.width / el.offsetWidth || 1,
            sy = r.height / el.offsetHeight || 1;
          x = (x - r.x) / sx - el.clientLeft;
          y = (y - r.y) / sy - el.clientTop;
          const child = el.contentDocument.elementFromPoint(x, y);
          if (child) {
            path.push(selector(el) + " (frame)");
            frames.push(el);
            el = child;
            continue;
          }
        }
        break;
      }
      if (!el || el === host) return null;
      return { el, frames, path, edits: new Map() };
    } finally {
      shield.style.pointerEvents = space ? "none" : "auto";
    }
  }
  function rect(t) {
    if (!t.el)
      return t.docRect
        ? round({
            ...t.docRect,
            x: t.docRect.x - scrollX,
            y: t.docRect.y - scrollY,
          })
        : round(t.rect);
    let r = round(t.el.getBoundingClientRect());
    for (const f of [...t.frames].reverse()) {
      const b = f.getBoundingClientRect(),
        sx = b.width / f.offsetWidth || 1,
        sy = b.height / f.offsetHeight || 1;
      r = {
        x: b.x + (r.x + f.clientLeft) * sx,
        y: b.y + (r.y + f.clientTop) * sy,
        width: r.width * sx,
        height: r.height * sy,
      };
    }
    return round(r);
  }
  function hints(t, index) {
    const e = t.el;
    if (!e) return [];
    const result = [];
    for (const key of [
      "data-source",
      "data-source-location",
      "data-inspector",
      "data-loc",
    ]) {
      const position = e
        .closest("[" + key + "]")
        ?.getAttribute(key)
        ?.match(/^(.{1,1024}?)[(:](\d+)(?::(\d+))?\)?$/);
      if (position) {
        result.push({
          kind: "element",
          target: index + 1,
          file: position[1],
          line: Number(position[2]),
          column: Number(position[3] || 0),
          tag: e.localName,
        });
        break;
      }
    }
    const component = e.closest("[data-component-file][data-component-name]");
    if (component) {
      const file = component.getAttribute("data-component-file"),
        name = component.getAttribute("data-component-name"),
        line = Number(component.getAttribute("data-component-line"));
      if (line > 0 && name && file)
        result.push({
          kind: "component",
          target: index + 1,
          file,
          line,
          component: name,
        });
    }
    if (t.react?.source)
      result.push({
        ...t.react.source,
        kind: "element",
        target: index + 1,
        tag: e.localName,
      });
    const props = [...t.edits.keys()].filter((k) => k !== "text");
    if (props.length) {
      let budget = 2048;
      const visit = (rules, file) => {
        for (const rule of rules) {
          if (--budget < 0 || result.length >= 8) break;
          if (rule.selectorText && e.matches(rule.selectorText)) {
            for (const property of props)
              if (rule.style.getPropertyValue(property))
                result.push({
                  target: index + 1,
                  kind: "css",
                  file,
                  selector: rule.selectorText,
                  property,
                });
          } else if (
            rule.cssRules &&
            (!rule.media ||
              e.ownerDocument.defaultView.matchMedia(rule.media.mediaText)
                .matches)
          )
            visit(rule.cssRules, file);
        }
      };
      for (const sheet of e.ownerDocument.styleSheets) {
        try {
          const url = new URL(sheet.href);
          if (url.origin === e.ownerDocument.location.origin)
            visit(sheet.cssRules, decodeURIComponent(url.pathname));
        } catch {}
      }
    }
    return result;
  }
  function visibleTargetText(element) {
    const control = "textarea,select,script,style,input,[contenteditable]";
    if (!element || element.closest(control)) return "";
    const walker = element.ownerDocument.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    let sample = "";
    for (let i = 0; i < 24 && sample.length < 160; i++) {
      const text = walker.nextNode();
      if (!text) break;
      const parent = text.parentElement;
      if (parent && !parent.closest(control) &&
          parent.checkVisibility({ visibilityProperty: true }))
        sample += " " + text.data.slice(0, 160);
    }
    return clean(sample, 160);
  }
  function describe(t) {
    if (!t.el) return { kind: "region", bounds: rect(t) };
    const e = t.el,
      role = e.getAttribute("role") || e.localName;
    const text = visibleTargetText(e);
    const root = e.getRootNode();
    const labelledBy = (e.getAttribute("aria-labelledby") || "")
      .trim()
      .split(/\s+/)
      .slice(0, 4)
      .map((id) => root.getElementById?.(id)?.textContent?.slice(0, 120) || "")
      .join(" ")
      .trim();
    const label = visibleTargetText(e.labels?.[0]);
    const landmark = e.closest("section,article,nav,main,aside,form");
    const heading = landmark?.querySelector("h1,h2,h3,h4,[role=heading]");
    let frameURL;
    if (t.frames.length) {
      const u = new URL(e.ownerDocument.URL);
      if (["http:", "https:"].includes(u.protocol))
        frameURL = u.origin + u.pathname;
    }
    const state = (attribute, mixed = false) => {
      const value = e.getAttribute(attribute);
      return value === "true" || value === "false" || (mixed && value === "mixed")
        ? value
        : undefined;
    };
    return {
      kind: t.quote ? "text" : "element",
      tag: clean(e.localName, 64),
      type: ["input", "button", "select", "textarea"].includes(e.localName)
        ? clean(e.type, 32) : undefined,
      text: text || undefined,
      expanded: state("aria-expanded"),
      checked: state("aria-checked", true),
      selected: state("aria-selected"),
      disabled: e.matches(":disabled") || state("aria-disabled") === "true" || undefined,
      frameURL,
      nearby:
        landmark?.getAttribute("aria-label")?.slice(0, 120) ||
        (heading && !e.contains(heading)
          ? visibleTargetText(heading).slice(0, 120)
          : undefined),
      role,
      name: clean(
        labelledBy ||
          e.getAttribute("aria-label") ||
          label ||
          e.getAttribute("alt") ||
          e.getAttribute("title") ||
          text,
        120,
      ),
      selector: selector(e),
      path: t.path,
      bounds: rect(t),
      quote: t.quote || undefined,
    };
  }
  const secretName =
    /token|secret|passw|api[-_]?key|session[-_]?id|csrf|xsrf|nonce|credential|authorization|x-amz-/i;
  const secretValue =
    /eyJ[\w-]{10,}\.|\b(?:sk|pk|rk|gh[opsu]|github_pat|glpat|xox[abeprs])[-_][\w-]{16,}|\bAKIA[A-Z0-9]{16}\b|(?:token|secret|password|passwd|api[-_]?key|session[-_]?id)["']?\s*[=:]\s*\S/i;
  const redact = (value) => (secretValue.test(value) ? "[redacted]" : value);
  // Addresses keep where they lead, without queries, fragments or inline data.
  function address(value, base) {
    try {
      const url = new URL(value, base);
      if (!["http:", "https:", "file:"].includes(url.protocol))
        return url.protocol + "…";
      return redact(
        (url.origin === new URL(base).origin ? "" : url.origin) + url.pathname,
      );
    } catch {
      return "";
    }
  }
  function attribute(e, name) {
    const value = e.getAttribute(name);
    if (!value) return "";
    if (secretName.test(name)) return "[redacted]";
    if (/^(href|src|action|formaction|poster|data|xlink:href)$/.test(name))
      return clean(address(value, e.baseURI), 200);
    return clean(redact(value), 200);
  }
  // A bounded outline of the markup. It never clones the element, which would
  // load its images again, and leaves out scripts and what the person typed.
  function markup(e, limit) {
    const typed = (n) =>
      n.isContentEditable ||
      n.closest("textarea,[contenteditable]:not([contenteditable=false])");
    let out = "";
    const escape = (s) => s.replace(/[&<>"]/g, (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
    const visit = (n, depth) => {
      if (out.length >= limit) return;
      if (n.nodeType === 3) {
        const text = clean(n.data.slice(0, 400), 200);
        if (text) out += escape(redact(text));
        return;
      }
      if (n.nodeType !== 1 || /^(script|style|noscript|template)$/.test(n.localName))
        return;
      out += "<" + n.localName;
      for (const { name } of [...n.attributes].slice(0, 24)) {
        if (/^on|^(value|srcset|srcdoc|nonce|integrity)$/.test(name)) continue;
        const value = attribute(n, name);
        out += " " + name + (value ? '="' + escape(value) + '"' : "");
      }
      out += ">";
      if (depth < 12 && !typed(n))
        for (let child = n.firstChild; child && out.length < limit; child = child.nextSibling)
          visit(child, depth + 1);
      if (!/^(area|br|col|embed|hr|img|input|link|meta|source|track|wbr)$/.test(n.localName))
        out += "</" + n.localName + ">";
    };
    visit(e, 0);
    return out.length > limit ? out.slice(0, limit) + "…" : out;
  }
  function computedStyles(e) {
    // A frame that reloaded leaves its old document without a window.
    const style = e.ownerDocument.defaultView?.getComputedStyle(e);
    if (!style) return [];
    const plain = /^(|auto|normal|none|static|0px|rgba\(0, 0, 0, 0\)|0px none .*)$/;
    return [
      "display", "position", "width", "height", "margin", "padding", "color",
      "background-color", "border", "border-radius", "font-family", "font-size",
      "font-weight", "line-height", "text-align", "z-index",
    ].flatMap((name) => {
      const value = clean(style.getPropertyValue(name), 160);
      return plain.test(value) || (name === "display" && value === "inline")
        ? [] : [name + ": " + value];
    });
  }
  const step = (n) =>
    n.localName +
    (n.id ? "#" + CSS.escape(n.id)
      : [...n.classList].slice(0, 2).map((v) => "." + CSS.escape(v)).join(""));
  function domPath(e) {
    const parts = [];
    for (let n = e; n && parts.length < 20; n = n.parentElement)
      parts.unshift(step(n));
    return clean(redact(parts.join(" > ")), 900);
  }
  function siblings(e) {
    const found = [];
    let before = e.previousElementSibling, after = e.nextElementSibling;
    for (let i = 0; i < 24 && found.length < 6 && (before || after); i++) {
      for (const n of [before, after]) {
        if (!n || n === host || found.length >= 6) continue;
        const r = n.getBoundingClientRect();
        if (!r.width && !r.height) continue;
        const text = redact(visibleTargetText(n).slice(0, 60));
        found.push(clean(redact(step(n)) + (text ? " " + JSON.stringify(text) : ""), 160));
      }
      before = before?.previousElementSibling;
      after = after?.nextElementSibling;
    }
    return found;
  }
  // What a submitted target adds to the description the editor works with.
  function report(t) {
    const desc = describe(t);
    if (!t.el) return desc;
    try {
      return { ...desc, ...context(t) };
    } catch {
      // The page context only helps; it must not block the annotation.
      return desc;
    }
  }
  function context(t) {
    const e = t.el, attributes = {};
    for (const name of ["id", "data-testid", "href", "src", "placeholder"]) {
      const value = attribute(e, name);
      if (value) attributes[name] = value;
    }
    return {
      class: attribute(e, "class") || undefined,
      attributes,
      components: t.react?.components,
      details: {
        path: domPath(e),
        siblings: siblings(e),
        styles: computedStyles(e),
        html: markup(e, 2000),
      },
    };
  }
  function anchor(t, r) {
    return {
      x: r.x + r.width * (t.point?.x ?? 0.5),
      y: r.y + r.height * (t.point?.y ?? 0.5),
    };
  }
  function elementTag(el) {
    return el.localName + (el.classList.length ? "." + el.classList[0] : "");
  }
  function labelOutline(label, tag, r) {
    label.hidden =
      !tag ||
      r.width <= 0 ||
      r.height <= 0 ||
      r.y + r.height < 0 ||
      r.x + r.width < 0 ||
      r.y >= innerHeight ||
      r.x >= innerWidth;
    if (label.hidden) return;
    label.textContent = tag;
    label.classList.toggle("inside", r.y < 25);
    label.style.left = Math.max(0, Math.min(-r.x + 2, r.width - 24)) + "px";
    label.style.top = (r.y < 25 ? Math.max(0, -r.y) + 2 : -4) + "px";
  }
  function outlineAt(el, t, number, activeTarget, r = rect(t)) {
    if (!frozen || !t.id) {
      const o = node("div", el, frozen ? "outline drawing-target" : "outline");
      position(o, r);
      if (activeTarget && !frozen)
        labelOutline(
          node("span", o, "element-tag"),
          t.el ? elementTag(t.el) : "",
          r,
        );
    }
    const pin = node("span", el, activeTarget ? "pin current" : "pin");
    const point = anchor(t, r);
    pin.style.left = point.x + "px";
    pin.style.top = point.y + "px";
    pin.textContent = number;
    pin.ariaHidden = "true";
  }
  const lockedElements = new Set();
  function updateMarks() {
    lockedElements.clear();
    for (const t of targets) lockedElements.add(t.el);
    for (const t of stored) lockedElements.add(t.el);
    syncGeometryObservers();
    marks.replaceChildren();
    if (frozen) {
      for (const t of snapshotMarks || [])
        outlineAt(
          marks,
          t,
          t.number,
          t.current,
          drawing.viewportRect(t.bounds),
        );
      return;
    }
    for (const t of stored)
      if (t.el?.isConnected) outlineAt(marks, t, t.number, false);
    targets.forEach((t, i) => {
      if (!t.el || t.el.isConnected)
        outlineAt(marks, t, i + 1, i === targets.length - 1);
    });
  }
  function placeCard() {
    if (card.hidden) return;
    const t = frozen ? snapshotMarks?.find((m) => m.current) : targets.at(-1);
    const targetBounds =
      t && (frozen ? drawing.viewportRect(t.bounds) : rect(t));
    const point = t ? anchor(t, targetBounds) : { x: 8, y: innerHeight - 32 };
    const w = card.offsetWidth,
      h = card.offsetHeight,
      gap = 18,
      edge = 8;
    let left = edge,
      top = innerHeight - h - edge;
    if (targetBounds) {
      if (point.x + gap + w <= innerWidth - edge || point.x - gap - w >= edge) {
        left =
          point.x + gap + w <= innerWidth - edge
            ? point.x + gap
            : point.x - gap - w;
        top = point.y - composer.offsetHeight / 2;
      } else {
        left = point.x - 22;
        const below = Math.min(
          targetBounds.y + targetBounds.height + 8,
          point.y + 44,
        );
        top =
          below + h + edge <= innerHeight
            ? below
            : Math.max(targetBounds.y - 8, point.y - 44) - h;
      }
    }
    const dock = dockBounds;
    left = Math.max(edge, Math.min(innerWidth - w - edge, left));
    top = Math.max(edge, Math.min(innerHeight - h - edge, top));
    if (
      dock &&
      left < dock.right + edge &&
      left + w > dock.left - edge &&
      top < dock.bottom + edge &&
      top + h > dock.top - edge
    ) {
      top = dock.top >= h + edge * 2 ? dock.top - h - edge : dock.bottom + edge;
    }
    card.style.left =
      Math.max(edge, Math.min(innerWidth - w - edge, left)) + "px";
    card.style.top =
      Math.max(edge, Math.min(innerHeight - h - edge, top)) + "px";
    colorPicker.place();
  }
  function reacquire(t) {
    if (!t.el || t.el.isConnected || !t.anchor) return;
    const { root, selector, name, role } = t.anchor;
    if (!/(#|\[data-testid=)/.test(selector)) return;
    let candidates;
    try {
      candidates = root.querySelectorAll(selector);
    } catch {
      return;
    }
    if (candidates.length !== 1) return;
    const el = candidates[0],
      next = { ...t, el },
      desc = describe(next);
    if (desc.role !== role || desc.name !== name) return;
    for (const [key, a] of t.edits) {
      if (
        key === "text" &&
        (!el.firstChild ||
          el.childNodes.length !== 1 ||
          el.firstChild.nodeType !== 3 ||
          el.firstChild.data !== a.old)
      )
        return;
      if (
        key !== "text" &&
        el.ownerDocument.defaultView
          .getComputedStyle(el)
          .getPropertyValue(key) !== a.old
      )
        return;
    }
    t.el = el;
    for (const [key, a] of t.edits) {
      if (key === "text") {
        a.node = el.firstChild;
      } else {
        a.inline = inlineStyles(el, key);
      }
      apply(t, key, a.value);
    }
  }
  function track() {
    if (!active) return;
    if (frozen) {
      placeCard();
      return;
    }
    if (targets.length || stored.length) {
      const last = targets.at(-1),
        element = last?.el;
      targets.forEach(reacquire);
      updateMarks();
      placeCard();
      if (element && !element.isConnected) {
        if (last.el.isConnected) showCard();
        else {
          heading.textContent = labels.reselect;
          original.hidden = adjustments.hidden = true;
          comment.placeholder = labels.reselect;
        }
      }
    }
  }
  function scheduleTrack() {
    if (currentPoint && !outline.hidden && !pendingFrame)
      pendingFrame = requestAnimationFrame(refreshHover);
    if (!tracking && active && !frozen && (targets.length || stored.length))
      tracking = requestAnimationFrame(() => {
        tracking = 0;
        track();
      });
  }
  const observed = new ResizeObserver(scheduleTrack);
  const cardSize = new ResizeObserver(placeCard);
  cardSize.observe(card);
  const watchedElements = new Set(),
    watchedRoots = new Map();
  // Scroll and mutation events stay inside their frame or shadow tree.
  function syncGeometryObservers() {
    const elements = new Set(),
      roots = new Set();
    for (const t of frozen ? [] : [...targets, ...stored]) {
      for (const el of [...(t.frames || []), t.el]) {
        if (!el) continue;
        if (el.isConnected) elements.add(el);
        roots.add(el.ownerDocument);
        const root = el.getRootNode();
        if (root.host) roots.add(root);
      }
      if (t.anchor?.root) roots.add(t.anchor.root);
    }
    for (const el of watchedElements)
      if (!elements.has(el)) {
        observed.unobserve(el);
        watchedElements.delete(el);
      }
    for (const el of elements)
      if (!watchedElements.has(el)) {
        observed.observe(el);
        watchedElements.add(el);
      }
    for (const [root, observer] of watchedRoots)
      if (!roots.has(root)) {
        root.removeEventListener("scroll", scheduleTrack, true);
        observer.disconnect();
        watchedRoots.delete(root);
      }
    for (const root of roots)
      if (!watchedRoots.has(root)) {
        const observer = new MutationObserver(scheduleTrack);
        observer.observe(root, {
          childList: true,
          attributes: true,
          characterData: true,
          subtree: true,
        });
        root.addEventListener("scroll", scheduleTrack, {
          capture: true,
          passive: true,
        });
        watchedRoots.set(root, observer);
      }
  }
  on(window, "scroll", scheduleTrack, { capture: true, passive: true });
  on(window, "resize", () => {
    if (frozen) {
      drawing.positionEditor();
      updateMarks();
    }
    placeCard();
    scheduleTrack();
  });
  on(comment, "input", placeCard);
  function refreshHover() {
    pendingFrame = 0;
    if (!currentPoint || frozen || space) return;
    const { x, y } = currentPoint;
    hover = hit(x, y);
    if (!hover) {
      outline.hidden = true;
      return;
    }
    showHover(hover);
  }
  function composedParent(el) {
    return (
      el.assignedSlot ||
      el.parentElement ||
      el.getRootNode().host ||
      el.ownerDocument.defaultView?.frameElement
    );
  }
  function within(el, ancestor) {
    for (let n = el; n; n = composedParent(n)) {
      if (n === ancestor) return true;
    }
    return false;
  }
  function selectable(el) {
    for (let n = el; n; n = composedParent(n))
      if (lockedElements.has(n)) return false;
    return !!el;
  }
  function lockTarget(target, multiple) {
    if (!selectable(target.el)) return;
    targets = targets.filter((t) => {
      if (multiple && !within(t.el, target.el)) return true;
      reset(t);
      return false;
    });
    if (targets.length >= 12) return;
    expandInspector(false);
    if (withImage) {
      drawing.reset();
      withImage = false;
      archived = null;
    }
    const desc = describe(target);
    target.anchor = {
      root: target.el.getRootNode(),
      selector: desc.selector,
      role: desc.role,
      name: desc.name,
    };
    selectionCleared = false;
    targets.push(target);
    hover = target;
    outline.hidden = true;
    updateMarks();
    showCard();
    if (!multiple) comment.focus();
  }
  function showHover(target) {
    if (!selectable(target.el)) {
      outline.hidden = true;
      return;
    }
    const r = rect(target);
    if (
      outline.hidden ||
      outlinedElement !== target.el ||
      r.x !== outlinedRect?.x ||
      r.y !== outlinedRect?.y ||
      r.width !== outlinedRect?.width ||
      r.height !== outlinedRect?.height
    ) {
      // Repeated hits must leave an in-flight transition alone. Geometry
      // updates on the same element should stay aligned with the page.
      const switching = !outline.hidden && outlinedElement !== target.el;
      if (!switching && outline.classList.contains("resize-transition")) {
        for (const animation of outline.getAnimations()) animation.cancel();
      }
      outline.classList.toggle("resize-transition", switching);
      position(outline, r);
      outlinedElement = target.el;
      outlinedRect = r;
    }
    labelOutline(hoverTag, elementTag(target.el), r);
    outline.hidden = false;
  }
  on(shield, "pointerleave", () => {
    if (start) return;
    shield.style.cursor = "";
    currentPoint = null;
    outline.hidden = true;
  });
  const suggestions = {
    "font-family": ["system-ui", "sans-serif", "serif", "monospace"],
    "font-weight": ["300", "400", "500", "600", "700"],
    "text-align": ["start", "center", "end", "justify"],
    display: ["block", "inline", "inline-block", "flex", "grid", "none"],
    "flex-direction": ["row", "column", "row-reverse", "column-reverse"],
    "align-items": ["start", "center", "end", "stretch", "baseline"],
    "justify-content": [
      "start",
      "center",
      "end",
      "space-between",
      "space-around",
      "space-evenly",
    ],
    "border-style": ["none", "solid", "dashed", "dotted", "double"],
  };
  const groups = {
    typography: ["font-size", "font-weight", "line-height", "text-align"],
    spacing: ["padding", "margin", "gap"],
    size: ["width", "height", "max-width"],
    layout: ["display", "align-items", "justify-content", "flex-direction"],
    border: ["border-width", "border-style", "border-color", "border-radius"],
  };
  function inlineStyles(e, key) {
    const edges = ["top", "right", "bottom", "left"];
    let names = [key];
    if (key === "padding" || key === "margin")
      names = edges.map((side) => key + "-" + side);
    if (key === "gap") names = ["row-gap", "column-gap"];
    if (key === "border-radius")
      names = ["top-left", "top-right", "bottom-right", "bottom-left"].map(
        (corner) => "border-" + corner + "-radius",
      );
    if (["border-width", "border-style", "border-color"].includes(key))
      names = edges.map((side) => "border-" + side + "-" + key.slice(7));
    return names.map((name) => [
      name,
      e.style.getPropertyValue(name),
      e.style.getPropertyPriority(name),
    ]);
  }
  function apply(t, key, value) {
    const entry = t.edits.get(key),
      e = t.el;
    if (key === "text") {
      if (entry.node.parentNode === e) entry.node.data = value;
    } else e.style.setProperty(key, value, "important");
  }
  function restore(t, k) {
    const a = t.edits.get(k);
    if (!a) return;
    if (k === "text") {
      if (a.node.parentNode === t.el && a.node.data === a.value)
        a.node.data = a.old;
    } else if (
      t.el.style.getPropertyValue(k) === a.applied &&
      t.el.style.getPropertyPriority(k) === "important"
    ) {
      t.el.style.removeProperty(k);
      for (const [name, value, priority] of a.inline)
        if (value) t.el.style.setProperty(name, value, priority);
    }
  }
  function reset(t) {
    for (const k of t.edits?.keys() || []) restore(t, k);
  }
  function buildAdjust(t) {
    colorPicker.close();
    adjustments.replaceChildren();
    original.hidden = true;
    adjustments.hidden = !t?.el?.isConnected || frozen;
    if (adjustments.hidden) return;
    const e = t.el,
      textNode =
        e.childNodes.length === 1 &&
        e.firstChild.nodeType === 3 &&
        !e.isContentEditable &&
        !e.closest("input,textarea,script,style,option")
          ? e.firstChild
          : null;
    const style = e.ownerDocument.defaultView.getComputedStyle(e);
    const current = (key) =>
      key === "text" ? textNode.data : style.getPropertyValue(key);
    const refreshRows = [];
    function field(parent, key) {
      const row = node("div", parent, "property");
      const name = node("label", row);
      const title = config.properties?.[key] || labels[key] || key;
      name.textContent = title;
      const control = node("div", row, "property-control");
      const color = ["color", "background-color", "border-color"].includes(key);
      let picker;
      if (color) {
        picker = button(control, title, "", () => {
          const entry = t.edits.get(key);
          const initial = entry && { ...entry };
          colorPicker.show(picker, style.getPropertyValue(key), (value) => {
            input.value = value;
            edit();
          }, () => {
            restore(t, key);
            t.edits.delete(key);
            if (initial) {
              t.edits.set(key, initial);
              apply(t, key, initial.value);
            }
            sync();
            for (const update of refreshRows) update();
            track();
          });
        });
        picker.className = "color-swatch";
        picker.setAttribute("aria-haspopup", "dialog");
        picker.setAttribute("aria-expanded", "false");
      }
      const input = node("input", control, "property-value");
      input.id = "property-" + key;
      name.htmlFor = input.id;
      input.maxLength = 512;
      input.spellcheck = false;
      if (suggestions[key]) {
        const choices = node("datalist", control);
        choices.id = "values-" + key;
        input.setAttribute("list", choices.id);
        for (const value of suggestions[key]) choices.append(new Option(value));
      }
      const undo = button(row, labels.undo + " · " + title, "↶", () => {
        restore(t, key);
        t.edits.delete(key);
        sync();
        for (const update of refreshRows) update();
        track();
        input.focus();
      });
      undo.className = "undo-property";
      function sync() {
        input.value = t.edits.get(key)?.value ?? current(key);
        input.removeAttribute("aria-invalid");
      }
      function refresh() {
        const entry = t.edits.get(key);
        undo.hidden = !entry;
        undo.title = entry
          ? labels.undo + " · " + entry.old + " → " + entry.value
          : labels.undo;
        if (picker) picker.style.setProperty("--swatch", style.getPropertyValue(key));
        original.hidden = t.edits.size === 0;
      }
      function edit() {
        const v = input.value;
        if (
          key !== "text" &&
          (!CSS.supports(key, v) ||
            (/[();{}@\\]/.test(v) &&
              !/^(?:rgba?|hsla?)\([\d.,% /+-]+\)$/.test(v)))
        ) {
          input.setAttribute("aria-invalid", "true");
          return;
        }
        input.removeAttribute("aria-invalid");
        let entry = t.edits.get(key);
        if (entry && v === entry.old) {
          restore(t, key);
          t.edits.delete(key);
        } else if (v !== current(key) || entry) {
          if (!entry) {
            entry = {
              old: current(key),
              inline: inlineStyles(e, key),
              node: textNode,
            };
            t.edits.set(key, entry);
          }
          apply(t, key, v);
          entry.value = v;
          entry.applied = e.style.getPropertyValue(key);
        }
        // Related computed values (e.g. width after padding changes) may also move.
        for (const update of refreshRows) update();
        track();
      }
      input.oninput = edit;
      input.onblur = () => {
        if (input.getAttribute("aria-invalid") === "true") sync();
      };
      refreshRows.push(() => {
        if (root.activeElement !== input && !t.edits.has(key)) sync();
        refresh();
      });
      sync();
      refresh();
    }
    if (textNode) field(adjustments, "text");
    for (const key of [
      "color",
      "background-color",
      "opacity",
      "font-family",
      ...groups.typography,
    ])
      field(adjustments, key);
    for (const key of ["spacing", "size", "layout", "border"]) {
      const section = node("details", adjustments, "property-group");
      node("summary", section).textContent = labels[key];
      for (const prop of groups[key]) field(section, prop);
    }
    let comparing = false;
    function previewOriginal() {
      if (comparing) return;
      comparing = true;
      for (const key of t.edits.keys()) restore(t, key);
    }
    function resumePreview() {
      if (!comparing) return;
      comparing = false;
      for (const [key, entry] of t.edits) apply(t, key, entry.value);
    }
    original.onpointerdown = (ev) => {
      original.setPointerCapture(ev.pointerId);
      previewOriginal();
    };
    original.onlostpointercapture = resumePreview;
    original.onkeydown = (ev) => {
      if (ev.key === " " || ev.key === "Enter") {
        ev.preventDefault();
        previewOriginal();
      }
    };
    original.onkeyup = original.onblur = resumePreview;
  }
  function chooseKeyboardTarget(e) {
    const base = hover || targets.at(-1);
    let el =
      base?.el || document.querySelector("main,button,a,h1") || document.body;
    const next = {
      ArrowDown: el.firstElementChild,
      ArrowUp: el.parentElement,
      ArrowLeft: el.previousElementSibling,
      ArrowRight: el.nextElementSibling,
    }[e.key];
    if (next && next !== host) el = next;
    hover = {
      el,
      frames: base?.frames || [],
      path: base?.path || [],
      edits: new Map(),
    };
    showHover(hover);
    if (e.key === "Enter") lockTarget(hover, e.shiftKey);
  }
  function showCard() {
    const t = targets.at(-1);
    heading.textContent = t?.el
      ? "<" + t.el.localName + ">"
      : t
        ? labels.region
        : labels.draw;
    card.ariaLabel = heading.textContent;
    comment.placeholder = labels.comment;
    card.hidden = false;
    cancel.hidden = frozen && !archived?.targets?.length;
    keep.hidden = !frozen;
    if (inspectorOpen) buildAdjust(t);
    placeCard();
  }
  on(shield, "pointermove", (e) => {
    if (!e.isTrusted) return;
    if (frozen) {
      drawing.move(e);
      shield.style.cursor = drawing.cursor(e);
      return;
    }
    if (
      start &&
      start.id === e.pointerId &&
      Math.hypot(e.clientX - start.x, e.clientY - start.y) > 5
    )
      start.dragged = true;
    currentPoint = { x: e.clientX, y: e.clientY };
    if (!pendingFrame) pendingFrame = requestAnimationFrame(refreshHover);
  });
  on(shield, "pointerdown", (e) => {
    if (!e.isTrusted || e.button !== 0 || !e.isPrimary) return;
    if (!frozen) {
      const el = hit(e.clientX, e.clientY)?.el,
        sel = el?.ownerDocument.getSelection();
      if (!selectable(el)) {
        e.preventDefault();
        return;
      }
      start = {
        id: e.pointerId,
        x: e.clientX,
        y: e.clientY,
        el,
        dragged: false,
      };
      if (
        sel?.rangeCount &&
        !el.closest("input,textarea,select,[contenteditable]") &&
        el.contains(sel.anchorNode) &&
        el.contains(sel.focusNode)
      )
        start.quote = clean(sel.toString(), 1024);
    }
    // Pointer-down's default focus action would blur and remove a newly
    // opened drawing text field immediately after this handler returns.
    if (frozen) e.preventDefault();
    shield.setPointerCapture(e.pointerId);
    shield.focus();
    if (frozen) {
      drawing.down(e);
      shield.style.cursor = drawing.cursor(e);
    }
  });
  on(shield, "pointerup", (e) => {
    if (!e.isTrusted) return;
    if (frozen) {
      drawing.up(e);
      shield.style.cursor = drawing.cursor(e);
      if (drawing.marked && card.hidden) showCard();
      return;
    }
    if (!start || start.id !== e.pointerId) return;
    const press = start;
    start = null;
    if (
      press.dragged ||
      Math.hypot(e.clientX - press.x, e.clientY - press.y) > 5
    )
      return;
    const t = hit(e.clientX, e.clientY);
    if (t?.el !== press.el) return;
    const bounds = rect(t);
    t.point = {
      x: Math.max(
        0,
        Math.min(1, (e.clientX - bounds.x) / Math.max(bounds.width, 1)),
      ),
      y: Math.max(
        0,
        Math.min(1, (e.clientY - bounds.y) / Math.max(bounds.height, 1)),
      ),
    };
    if (press.quote) t.quote = press.quote;
    lockTarget(t, e.shiftKey);
  });
  on(shield, "pointercancel", () => {
    start = null;
    drawing.up();
    shield.style.cursor = "";
  });
  on(shield, "lostpointercapture", () => {
    if (frozen) drawing.up();
    if (shield.style.cursor === "grabbing") shield.style.cursor = "";
    start = null;
  });
  function browse(value) {
    space = value;
    shield.style.pointerEvents = value ? "none" : "auto";
    outline.hidden = true;
  }
  on(
    window,
    "keydown",
    (e) => {
      if (!e.isTrusted || e.isComposing || e.keyCode === 229 || surface.inert)
        return;
      if (root.activeElement?.matches(".drawing-text")) return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopImmediatePropagation();
        if (e.repeat) return;
        if (colorPicker.open) colorPicker.cancel();
        else if (targets.length || archived?.targets?.length) cancelSelection();
        else notify("close");
        return;
      }
      if (root.activeElement?.matches("input,textarea,select")) return;
      if (
        !frozen &&
        !space &&
        root.activeElement === shield &&
        ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Enter"].includes(
          e.key,
        )
      ) {
        e.preventDefault();
        chooseKeyboardTarget(e);
        return;
      }
      if (inspectorOpen && card.contains(root.activeElement)) return;
      if (
        e.code === "Space" &&
        !frozen &&
        !root.activeElement?.closest("button,summary")
      ) {
        e.preventDefault();
        browse(true);
      }
      if (frozen && (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "z") {
        e.preventDefault();
        drawing.undo(e.shiftKey);
        return;
      }
      if (frozen && (e.key === "Delete" || e.key === "Backspace")) {
        e.preventDefault();
        drawing.remove();
      }
    },
    { capture: true },
  );
  on(
    window,
    "keyup",
    (e) => {
      if (e.code === "Space" && space) browse(false);
    },
    { capture: true },
  );
  on(window, "blur", () => {
    if (space) browse(false);
  });
  function mode(draw) {
    frozen = draw;
    surface.toggleAttribute("data-drawing", draw);
    shield.style.cursor = "";
    drawing.show(draw);
    outline.hidden = true;
    updateMarks();
    refreshCard();
  }
  function refreshCard() {
    if (
      targets.length ||
      drawing.marked ||
      comment.value ||
      archived?.targets?.length
    )
      showCard();
    else card.hidden = true;
    placeCard();
  }
  function cancelSelection() {
    hover = currentPoint = start = null;
    cancelAnimationFrame(pendingFrame);
    pendingFrame = 0;
    if (frozen && archived) {
      targets.forEach(reset);
      targets = [];
      for (const key of ["targets", "changes", "hints"]) archived[key] = [];
      archived.needsImage = false;
      if (snapshotMarks) snapshotMarks = snapshotMarks.filter((m) => m.id);
      drawing.setTargets([]);
      comment.value = "";
      expandInspector(false);
      updateMarks();
      refreshCard();
    } else clear();
    selectionCleared = true;
    shield.focus();
  }
  function clear() {
    archived = null;
    retainedImage = forceViewportImage = false;
    drawingJSON = "";
    targets.forEach(reset);
    targets = [];
    selectionCleared = false;
    withImage = false;
    encoded = incoming = "";
    comment.value = "";
    expandInspector(false);
    card.hidden = outline.hidden = true;
    updateMarks();
  }
  clear();
  shield.focus();
  return {
    applyTheme(values) {
      applyTheme(values);
      drawing.setTheme(values);
    },
    setDock(bounds) {
      dockBounds = bounds && {
        left: bounds[0] * innerWidth,
        top: bounds[1] * innerHeight,
        right: bounds[2] * innerWidth,
        bottom: bounds[3] * innerHeight,
      };
      placeCard();
    },
    brush(tool, color, width) {
      drawing.configure(color, width);
      if (tool === "undo" || tool === "redo") drawing.undo(tool === "redo");
      else if (tool === "remove") drawing.remove();
      else drawing.use(tool);
    },
    editObjects() {
      drawing.use("objects");
    },
    syncPins(order) {
      stored = stored.filter((t) => order.includes(t.id));
      for (const t of stored) t.number = order.indexOf(t.id) + 1;
      if (snapshotMarks) {
        snapshotMarks = snapshotMarks.filter(
          (m) => !m.id || order.includes(m.id),
        );
        for (const m of snapshotMarks)
          if (m.id) m.number = order.indexOf(m.id) + 1;
      }
      updateMarks();
    },
    wait() {
      if (pendingAction) {
        const action = pendingAction;
        pendingAction = null;
        return action;
      }
      return new Promise((resolve) => (listener = resolve));
    },
    selectionState() {
      return {
        comment: comment.value,
        hasDrawing: drawing.marked,
        selectionCleared,
      };
    },
    resumeSelection(state) {
      if (state.selectionCleared) cancelSelection();
      comment.value = state.comment;
      if (comment.value || targets.length || state.hasDrawing) showCard();
      return state.hasDrawing;
    },
    // The host reads each probed element's components in the page's world.
    probe() {
      probed = targets.filter((t) => t.el && !t.react);
      return probed.length;
    },
    probedElement(i) {
      return probed[i]?.el;
    },
    setComponents(i, react) {
      if (probed[i]) probed[i].react = react;
    },
    captureSelection() {
      const mark = (t, number, current) => ({
        id: t.id,
        bounds: rect(t),
        point: t.point,
        number,
        current,
      });
      return {
        marks: [
          ...stored
            .filter((t) => t.el?.isConnected)
            .map((t) => mark(t, t.number, false)),
          ...targets.flatMap((t, i) =>
            t.el && !t.el.isConnected
              ? []
              : [mark(t, i + 1, i === targets.length - 1)],
          ),
        ],
        ...this.read(),
        selectionCleared,
        scroll: { x: scrollX, y: scrollY },
      };
    },
    updateSelection(record, tool) {
      comment.value = record.comment;
      selectionCleared = !!record.selectionCleared;
      const sameViewport =
        record.width === archived.width &&
        record.height === archived.height &&
        archived.scroll?.x === record.scroll.x &&
        archived.scroll?.y === record.scroll.y;
      // Details follow hover and animation; they do not make a new selection.
      const selected = (list) =>
        JSON.stringify(list.map(({ details, ...t }) => t));
      const targetsChanged =
        selected(record.targets) !== selected(archived.targets);
      if (sameViewport) snapshotMarks = record.marks;
      if (selectionCleared || record.targets.length) {
        if (sameViewport) {
          forceViewportImage = false;
          drawing.setTargets(record.targets.map((t) => t.bounds));
        }
        else if (targetsChanged) {
          forceViewportImage = record.targets.length > 0;
          if (snapshotMarks) snapshotMarks = snapshotMarks.filter((m) => m.id);
          drawing.setTargets([]);
        }
        for (const key of ["targets", "changes", "hints", "needsImage"])
          archived[key] = record[key];
      }
      if (tool) drawing.use(tool);
      updateMarks();
      refreshCard();
    },
    prepareCapture() {
      const record = this.captureSelection();
      // The native editing surface covers this document during capture. Keep
      // its DOM, focus and layout intact so controls stay usable on return.
      surface.style.visibility = "hidden";
      return record;
    },
    captureComplete() {
      surface.style.visibility = "";
    },
    async showPreview() {
      preview = node("img", surface, "page-preview");
      preview.alt = "";
      preview.src = "data:image/jpeg;base64," + incoming;
      incoming = "";
      await preview.decode();
      // Give Chromium a chance to submit the decoded image before the host
      // exposes this editor. Occluded renderers may throttle animation frames.
      await new Promise((resolve) => {
        const timeout = setTimeout(resolve, 100);
        requestAnimationFrame(() =>
          requestAnimationFrame(() => {
            clearTimeout(timeout);
            resolve();
          }),
        );
      });
    },
    async openCapture(record, tool = "pen") {
      const { marks: visibleMarks, ...selection } = record;
      snapshotMarks = visibleMarks;
      archived = selection;
      comment.value = record.comment;
      rectBeforeCapture = { width: record.width, height: record.height };
      capturedRects = record.targets.map((t) => t.bounds);
      await this.finish();
      drawing.use(tool);
      preview?.remove();
      preview = null;
    },
    prepare() {
      archived = this.read();
      modeBeforeCapture = frozen;
      rectBeforeCapture = { width: innerWidth, height: innerHeight };
      capturedRects = targets.map(rect);
      surface.hidden = true;
      incoming = "";
      return rectBeforeCapture;
    },
    appendImage(chunk) {
      incoming += chunk;
    },
    async finish() {
      try {
        await drawing.load(
          incoming,
          rectBeforeCapture.width,
          rectBeforeCapture.height,
          capturedRects,
        );
        withImage = true;
        mode(true);
      } finally {
        incoming = "";
        surface.hidden = false;
      }
    },
    recover() {
      surface.style.visibility = "";
      host.style.setProperty("pointer-events", "none", "important");
      surface.inert = false;
      archived = null;
      surface.hidden = false;
      mode(modeBeforeCapture || false);
    },
    mode() {
      if (drawing.ready) {
        mode(!frozen);
        return true;
      }
      return false;
    },
    read() {
      drawing.finishText();
      if (archived)
        return {
          ...archived,
          comment: comment.value.trim(),
          notes: drawing.notes,
          hasImage: drawing.marked || archived.needsImage || retainedImage,
          marked: drawing.marked,
          needsImage: false,
        };
      const descriptions = targets.map(report);
      const changes = targets.flatMap((t, i) =>
        Array.from(t.edits || [], ([property, a]) => ({
          target: i + 1,
          property,
          before: a.old,
          after: a.value,
        })),
      );
      return {
        comment: comment.value.trim(),
        targets: descriptions,
        changes,
        hints: targets.flatMap(hints).slice(0, 16),
        notes: drawing.notes,
        hasImage: withImage,
        marked: drawing.marked,
        needsImage:
          !withImage &&
          (targets.length > 1 ||
            targets.some((t) => !t.el) ||
            changes.some((change) => groups.layout.includes(change.property))),
        width: innerWidth,
        height: innerHeight,
      };
    },
    pack() {
      encoded = new TextEncoder()
        .encode(JSON.stringify(drawing.snapshot()))
        .toBase64();
      return encoded.length;
    },
    appendDrawing(chunk) {
      drawingJSON += chunk;
    },
    restoreSelection(meta) {
      comment.value = meta.comment || "";
      // Rebind only a unique target on its saved page and frame path.
      const unique = (root, query) => {
        const matches = root?.querySelectorAll(query);
        return matches?.length === 1 ? matches[0] : null;
      };
      try {
        const url = new URL(location.href);
        url.search = url.hash = "";
        if (url.href !== new URL(meta.pageUrl).href || !meta.selection?.length)
          throw Error();
        for (const saved of meta.selection) {
          let scope = document;
          const frames = [], path = saved.path || [];
          for (const step of path) {
            const match = /^(.*) \((shadow|frame)\)$/.exec(step);
            if (!match) throw Error();
            const parent = unique(scope, match[1]);
            if (match[2] === "frame") {
              frames.push(parent);
              scope = parent?.contentDocument;
            } else scope = parent?.shadowRoot;
          }
          const el = unique(scope, saved.selector);
          if (!el || el === host) throw Error();
          const target = { el, frames, path, quote: saved.quote, edits: new Map() };
          const desc = describe(target);
          const changes = (meta.changes || []).filter(c => c.target === targets.length + 1);
          const textEdit = changes.find(c => c.property === "text");
          if (desc.role !== saved.role || desc.frameURL !== saved.frameURL ||
              (desc.name !== saved.name && !(textEdit && el.textContent === textEdit.before))) throw Error();
          lockTarget(target, true);
          if (targets.at(-1) !== target) throw Error();
          if (changes.length) {
            buildAdjust(target);
            for (const change of changes) {
              const field = root.getElementById("property-" + change.property);
              if (!field || field.value !== change.before) throw Error();
              field.value = change.after;
              field.oninput();
              if (!target.edits.has(change.property)) throw Error();
            }
          }
        }
        targets.at(-1).el.scrollIntoView({ block: "nearest", inline: "nearest" });
        showCard();
      } catch {
        // Keep the draft intact while the user chooses a replacement target.
        clear();
        comment.value = meta.comment || "";
        showCard();
        comment.placeholder = heading.textContent = labels.reselect;
      }
      comment.focus();
    },
    async restore(meta) {
      try {
        const state = JSON.parse(drawingJSON);
        if (state.version !== 1 || !Array.isArray(state.shapes))
          throw Error("Unavailable drawing");
        rectBeforeCapture = { width: state.width, height: state.height };
        await drawing.load(incoming, state.width, state.height, state.targets);
        drawing.recover(state);
        withImage = true;
        retainedImage = true;
        comment.value = meta.comment || "";
        archived = {
          targets: meta.selection || [],
          changes: meta.changes || [],
          notes: drawing.notes,
          width: state.width,
          height: state.height,
        };
        mode(true);
      } finally {
        drawingJSON = incoming = "";
        surface.hidden = false;
      }
    },
    encode() {
      encoded = drawing.export(forceViewportImage);
      return encoded.length;
    },
    chunk(offset) {
      return encoded.slice(offset, offset + 131072);
    },
    continueDrawing(number, id) {
      for (const m of snapshotMarks || []) {
        if (!m.id) Object.assign(m, { id, number, current: false });
      }
      drawing.newMark();
      retainedImage = forceViewportImage = false;
      updateMarks();
      comment.value = "";
      archived = {
        targets: [],
        changes: [],
        width: rectBeforeCapture.width,
        height: rectBeforeCapture.height,
        scroll: archived?.scroll,
      };
      showCard();
    },
    accepted(number, id, hasTargets = true) {
      host.style.setProperty("pointer-events", "none", "important");
      surface.inert = false;
      surface.hidden = false;
      for (const t of targets)
        if (hasTargets && t.el)
          stored.push({ ...t, number, id, edits: new Map() });
      drawing.reset();
      mode(false);
      clear();
    },
    close() {
      active = false;
      notify("close");
      abort.abort();
      observed.disconnect();
      cardSize.disconnect();
      for (const [root, observer] of watchedRoots) {
        root.removeEventListener("scroll", scheduleTrack, true);
        observer.disconnect();
      }
      watchedRoots.clear();
      cancelAnimationFrame(tracking);
      cancelAnimationFrame(pendingFrame);
      targets.forEach(reset);
      host.remove();
      delete globalThis.hearthAnnotation;
    },
  };
}

// A single picker stays outside the inspector's scrolling and clipping surface.
function annotationColorPicker(surface, labels, node, button, glyph) {
  const panel = node("div", surface, "annotation-color-picker");
  panel.popover = "manual";
  panel.setAttribute("role", "dialog");
  const label = (key) => labels["picker-" + key] || key;
  const well = node("div", panel, "picker-well");
  well.tabIndex = 0;
  well.setAttribute("role", "slider");
  well.ariaLabel = label("well");
  well.ariaValueMin = "0";
  well.ariaValueMax = "100";
  node("span", well, "picker-marker");
  const bar = node("div", panel, "picker-hue-row");
  const swatch = node("span", bar, "picker-preview");
  const sliders = node("div", bar, "picker-sliders");
  const hueInput = node("input", sliders, "picker-hue");
  hueInput.type = "range";
  hueInput.min = "0";
  hueInput.max = "359";
  hueInput.ariaLabel = label("hueSlider");
  const alphaInput = node("input", sliders, "picker-alpha");
  alphaInput.type = "range";
  alphaInput.min = "0";
  alphaInput.max = "100";
  alphaInput.ariaLabel = label("opacity");
  const channels = node("div", panel, "picker-channels");
  const fields = node("div", channels, "picker-fields");
  const format = button(channels, label("format"), "", () => cycle(1));
  format.className = "picker-format";
  const formatLabels = node("span", format, "picker-format-labels");
  glyph(node("span", format), "color-format", "↕");
  const modes = [
    [["red", "R", 255], ["green", "G", 255], ["blue", "B", 255]],
    [["hue", "H", 359], ["saturation", "S", 100], ["lightness", "L", 100]],
    [["hex", "HEX", 0]],
  ];
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 1;
  const pixel = canvas.getContext("2d", { willReadFrequently: true });
  const clamp = (v, max = 1) => Math.min(max, Math.max(0, v));
  const hex = (rgb) => "#" + rgb.map((v) => v.toString(16).padStart(2, "0")).join("");
  let anchor, change, revert;
  let h = 0, s = 0, v = 1, alpha = 1, mode = 0, changed = false;
  let revealOnColorChange = false;
  let pointer = null;

  function setRGB(rgb) {
    const [r, g, b] = rgb.map((value) => value / 255);
    v = Math.max(r, g, b);
    const span = v - Math.min(r, g, b);
    s = v ? span / v : 0;
    if (span) {
      const sector = v === r ? (g - b) / span : v === g ? (b - r) / span + 2 : (r - g) / span + 4;
      h = (sector * 60 + 360) % 360;
    }
  }
  function rgb() {
    return [5, 3, 1].map((n) => {
      const k = (n + h / 60) % 6;
      return Math.round(255 * (v - v * s * Math.max(0, Math.min(k, 4 - k, 1))));
    });
  }
  function hsl() {
    const lightness = v * (1 - s / 2);
    const saturation = lightness > 0 && lightness < 1
      ? (v - lightness) / Math.min(lightness, 1 - lightness)
      : 0;
    return [h, saturation * 100, lightness * 100];
  }
  function cssColor(color) {
    return alpha === 1 ? hex(color) : `rgba(${color.join(", ")}, ${alpha})`;
  }
  function refresh(skip) {
    const color = rgb();
    well.style.setProperty("--hue", h);
    well.style.setProperty("--saturation", `${s * 100}%`);
    well.style.setProperty("--darkness", `${(1 - v) * 100}%`);
    well.ariaValueNow = String(Math.round(v * 100));
    well.ariaValueText = cssColor(color);
    swatch.style.setProperty("--picker-color", cssColor(color));
    hueInput.value = String(Math.min(359, Math.round(h)));
    alphaInput.value = String(Math.round(alpha * 100));
    alphaInput.ariaValueText = `${alphaInput.value}%`;
    alphaInput.style.setProperty("--picker-opaque-color", hex(color));
    const values = mode === 0 ? color : mode === 1 ? hsl().map(Math.round) : [hex(color)];
    for (const [i, input] of Array.from(fields.children).entries()) {
      if (input === skip) continue;
      input.value = String(i === 0 && mode === 1 ? values[i] % 360 : values[i]);
      input.removeAttribute("aria-invalid");
    }
  }
  function publish(skip) {
    if (!anchor) return;
    // The first color edit on a transparent property should show the chosen color.
    if (revealOnColorChange) {
      alpha = 1;
      revealOnColorChange = false;
    }
    changed = true;
    change(cssColor(rgb()));
    refresh(skip);
  }
  function renderFields() {
    fields.replaceChildren();
    formatLabels.replaceChildren();
    for (const [i, [key, short, max]] of modes[mode].entries()) {
      const input = node("input", fields);
      input.type = "text";
      input.ariaLabel = label(key);
      input.inputMode = mode === 2 ? "text" : "numeric";
      input.maxLength = mode === 2 ? 7 : 3;
      input.spellcheck = false;
      node("span", formatLabels).textContent = short;
      input.addEventListener("focus", () => input.select());
      input.addEventListener("blur", () => refresh());
      input.addEventListener("input", () => {
        const text = input.value.trim();
        const valid = mode === 2 ? /^#?[0-9a-f]{6}$/i.test(text) : /^\d{1,3}$/.test(text) && +text <= max;
        if (!valid) {
          input.setAttribute("aria-invalid", "true");
          return;
        }
        input.removeAttribute("aria-invalid");
        if (mode === 2) {
          setRGB(text.replace(/^#/, "").match(/../g).map((part) => parseInt(part, 16)));
        } else if (mode === 0) {
          const channels = rgb();
          channels[i] = +text;
          setRGB(channels);
        } else {
          const channels = hsl();
          channels[i] = +text;
          const [hue, saturation, lightness] = channels;
          const l = lightness / 100;
          h = hue;
          v = l + (saturation / 100) * Math.min(l, 1 - l);
          s = v ? 2 * (1 - l / v) : 0;
        }
        publish(input);
      });
    }
    refresh();
  }
  function cycle(direction) {
    mode = (mode + direction + modes.length) % modes.length;
    renderFields();
  }
  format.addEventListener("keydown", (e) => {
    if (!["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(e.key)) return;
    e.preventDefault();
    cycle(e.key === "ArrowUp" || e.key === "ArrowLeft" ? -1 : 1);
  });
  hueInput.addEventListener("input", () => {
    h = +hueInput.value;
    publish();
  });
  alphaInput.addEventListener("input", () => {
    revealOnColorChange = false;
    alpha = +alphaInput.value / 100;
    publish();
  });
  function point(e) {
    const bounds = well.getBoundingClientRect();
    s = clamp((e.clientX - bounds.left) / bounds.width);
    v = 1 - clamp((e.clientY - bounds.top) / bounds.height);
    publish();
  }
  well.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || pointer !== null) return;
    pointer = e.pointerId;
    well.setPointerCapture(pointer);
    point(e);
  });
  well.addEventListener("pointermove", (e) => {
    if (e.pointerId === pointer) point(e);
  });
  well.addEventListener("lostpointercapture", () => { pointer = null; });
  well.addEventListener("keydown", (e) => {
    const step = e.shiftKey ? 0.08 : 0.01;
    switch (e.key) {
      case "ArrowLeft": s = clamp(s - step); break;
      case "ArrowRight": s = clamp(s + step); break;
      case "ArrowUp": v = clamp(v + step); break;
      case "ArrowDown": v = clamp(v - step); break;
      default: return;
    }
    e.preventDefault();
    publish();
  });
  panel.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && e.target !== format) {
      e.preventDefault();
      close(true);
    } else if (e.key === "Tab" && (e.shiftKey ? e.target === well : e.target === format)) {
      e.preventDefault();
      (e.shiftKey ? format : well).focus();
    }
  });

  function place() {
    if (!anchor) return;
    const a = anchor.getBoundingClientRect();
    const edge = 8;
    const gap = parseFloat(surface.style.getPropertyValue("--popup-trigger-gap")) || 4;
    const clip = anchor.closest(".adjustments")?.getBoundingClientRect();
    if (!anchor.isConnected || !a.width || a.bottom <= (clip?.top ?? 0) || a.top >= (clip?.bottom ?? innerHeight)) {
      close();
      return;
    }
    const w = panel.offsetWidth, h = panel.offsetHeight;
    panel.style.left = Math.max(edge, Math.min(a.left, innerWidth - w - edge)) + "px";
    const top = a.bottom + gap + h <= innerHeight - edge ? a.bottom + gap : a.top - h - gap;
    panel.style.top = Math.max(edge, Math.min(top, innerHeight - h - edge)) + "px";
  }
  function close(focus = false) {
    if (!anchor) return;
    const previous = anchor;
    anchor = change = revert = null;
    pointer = null;
    previous.setAttribute("aria-expanded", "false");
    panel.hidePopover();
    if (focus && previous.isConnected) previous.focus({ preventScroll: true });
  }
  return {
    get open() { return Boolean(anchor); },
    show(trigger, value, onChange, onCancel) {
      if (anchor === trigger) {
        close(true);
        return;
      }
      close();
      anchor = trigger;
      change = onChange;
      revert = onCancel;
      changed = false;
      mode = 0;
      h = 0;
      pixel.clearRect(0, 0, 1, 1);
      pixel.fillStyle = "#000";
      pixel.fillStyle = value;
      const normalized = pixel.fillStyle;
      // Read unpremultiplied sRGB channels directly when the canvas serialized them.
      const rgba = normalized.match(/^rgba?\(([\d.]+),\s*([\d.]+),\s*([\d.]+)(?:,\s*([\d.]+))?\)$/);
      if (normalized.startsWith("#")) {
        alpha = 1;
        setRGB(normalized.slice(1).match(/../g).map((part) => parseInt(part, 16)));
      } else if (rgba) {
        alpha = rgba[4] === undefined ? 1 : +rgba[4];
        setRGB(rgba.slice(1, 4).map((channel) => Math.round(+channel)));
      } else {
        pixel.fillRect(0, 0, 1, 1);
        const [r, g, b, a] = pixel.getImageData(0, 0, 1, 1).data;
        alpha = a / 255;
        setRGB([r, g, b]);
      }
      revealOnColorChange = alpha === 0;
      panel.ariaLabel = trigger.ariaLabel;
      renderFields();
      trigger.setAttribute("aria-expanded", "true");
      panel.showPopover();
      place();
      if (anchor) well.focus({ preventScroll: true });
    },
    place,
    close,
    cancel() {
      if (changed) revert?.();
      close(true);
    },
    dismissOutside(e) {
      if (anchor && e.target !== anchor && !panel.contains(e.target)) close();
    },
  };
}
