// The isolated world owns element identity for one document.
globalThis.hearthBrowser ??= (() => {
  let nextRef = 0;
  const ids = new WeakMap();
  const refs = new Map();
  function reference(el) {
    let id = ids.get(el);
    if (!id) {
      id = ++nextRef;
      ids.set(el, id);
    }
    refs.set(id, new WeakRef(el));
    return id;
  }
  function element(ref) {
    const el = refs.get(ref)?.deref();
    if (!attached(el)) throw Error("stale_ref");
    return el;
  }
  const interactive = 'button,input,textarea,select,a[href],summary,[role],[contenteditable]:not([contenteditable="false"]),[tabindex]';
  const regions = 'main,nav,section,article,form,fieldset,dialog,aside,[role=region],[role=dialog]';
  const compact = [interactive, regions, 'h1,h2,h3,h4,h5,h6,label,legend,p,li,[aria-live]'].join(',');
  const pickerFormats = {date: 'YYYY-MM-DD', time: 'HH:MM', 'datetime-local': 'YYYY-MM-DDTHH:MM', month: 'YYYY-MM', week: 'YYYY-W01'};
  const textInputs = new Set(['text', 'search', 'url', 'tel', 'email', 'password', 'number', ...Object.keys(pickerFormats)]);
  const editable = el => el.localName === 'textarea' ||
    (el.localName === 'input' ? textInputs.has(el.type) : el.hasAttribute('contenteditable') && el.isContentEditable);
  const clean = (s, cap = 180) => (s || '').replace(/\s+/g, ' ').trim().slice(0, cap);
  function attached(node) {
    while (node?.isConnected) {
      const doc = node.ownerDocument;
      if (doc === document) return true;
      node = doc.defaultView?.frameElement;
      if (!node || node.contentDocument !== doc) return false;
    }
    return false;
  }
  function visible(el) {
    const style = el.ownerDocument.defaultView.getComputedStyle(el);
    if (!el.getClientRects().length || style.visibility !== 'visible' || el.closest('[aria-hidden=true],[inert]')) return false;
    const frame = el.ownerDocument.defaultView.frameElement;
    return !frame || visible(frame);
  }
  function snapshot(args) {
    for (const [id, ref] of refs) if (!attached(ref.deref())) refs.delete(id);
    const root = args.scope ? element(args.scope) : document.body;
    if (!root) return {title: document.title, url: location.href, items: [], truncated: false};
    const max = args.full ? 180 : 85;
    const items = [];
    let truncated = false;
    const candidates = args.full ? '*' : compact;
    let inspected = 0;
    const encoder = new TextEncoder();
    let optionsBudget = 6144;
    function selectOptions(el) {
      const options = [];
      const count = Math.min(el.options.length, 50);
      let optionsTruncated = count !== el.options.length;
      let budget = Math.min(optionsBudget, args.scope && el === root ? 6144 : 1024);
      for (let i = 0; i < count; i++) {
        const option = el.options[i];
        // A select action matches the full value, so never publish a partial one.
        if (option.value.length > 512) {
          optionsTruncated = true;
          continue;
        }
        const item = {value: option.value, label: clean(option.label), selected: option.selected, disabled: option.matches(':disabled')};
        const size = encoder.encode(JSON.stringify(item)).length + 1;
        if (size > budget) {
          optionsTruncated = true;
          continue;
        }
        options.push(item);
        budget -= size;
        optionsBudget -= size;
      }
      return {options, optionsTruncated: optionsTruncated || undefined};
    }
    function scan(root, frames) {
      const doc = root.ownerDocument;
      // Skip unrendered, inert and aria-hidden subtrees whole, so their
      // descendants do not spend the inspection budget. A display: contents
      // wrapper has no box of its own, but its children render.
      const cursor = doc.createTreeWalker(root, NodeFilter.SHOW_ELEMENT, el => {
        if (el.hasAttribute('inert') || el.getAttribute('aria-hidden') === 'true') return NodeFilter.FILTER_REJECT;
        if (el.checkVisibility?.() !== false) return NodeFilter.FILTER_ACCEPT;
        return getComputedStyle(el).display === 'contents' ? NodeFilter.FILTER_SKIP : NodeFilter.FILTER_REJECT;
      });
      for (let el = root; el; el = cursor.nextNode()) {
        if (++inspected > 10000 || items.length >= max) { truncated = true; return; }
        if (!visible(el)) continue;
        if (el.localName === 'iframe') {
          const name = clean(el.title || el.getAttribute('aria-label') || el.name || el.getAttribute('src'), 100);
          const child = el.contentDocument;
          items.push({id: reference(el), role: 'iframe', text: name, frames: frames.length ? frames : undefined, inaccessible: !child || undefined});
          if (child?.body) scan(child.body, [...frames, name || 'iframe']);
          if (truncated) return;
          continue;
        }
        if (!el.matches(candidates)) continue;
        const attr = (name) => el.getAttribute(name);
        const action = el.matches(interactive);
        const region = el.matches(regions);
        if (!region && !action && el.childElementCount && !el.matches(compact)) continue;
        const tag = el.localName;
        const labelled = attr('aria-labelledby')?.split(/\s+/).map(id => doc.getElementById(id)?.innerText).join(' ');
        const text = clean(attr('aria-label') || labelled || [...(el.labels || [])].map(label => label.innerText).join(' ') ||
          attr('alt') || attr('placeholder') || (region ? el.querySelector('h1,h2,h3,h4,h5,h6,legend')?.innerText : el.innerText) || attr('title'));
        if (!text && !action && !region) continue;
        const parent = el.parentElement?.closest(regions);
        const area = parent && clean(parent.getAttribute('aria-label') || parent.querySelector('h1,h2,h3,h4,h5,h6,legend')?.innerText, 100);
        const checked = el.matches('input[type=checkbox],input[type=radio]') ? (el.indeterminate ? 'mixed' : String(el.checked)) : attr('aria-checked');
        const optionDetails = tag === 'select' ? selectOptions(el) : undefined;
        items.push({id: reference(el), role: clean(attr('role') || (tag === 'input' ? el.type || tag : tag), 40),
          text, area: area || undefined, disabled: el.matches(':disabled,[aria-disabled=true]') || undefined,
          checked: checked || undefined, ...optionDetails, frames: frames.length ? frames : undefined});
      }
    }
    const parents = [];
    for (let frame = root.ownerDocument.defaultView.frameElement; frame; frame = frame.ownerDocument.defaultView.frameElement) {
      parents.unshift(clean(frame.title || frame.getAttribute('aria-label') || frame.name || frame.getAttribute('src'), 100) || 'iframe');
    }
    scan(root, parents);
    return {title: clean(document.title, 250), url: location.href, items, truncated};
  }
  function target(args) {
    const el = element(args.ref);
    if (!visible(el) || (args.action && el.matches(':disabled,[aria-disabled=true]'))) throw Error("Element is not available");
    if (typeof args.checked === 'boolean' && checkedStateMatches(el, args.checked)) return {alreadyChecked: true};
    if (args.type && (!editable(el) || el.readOnly)) throw Error("Element is not editable");
    if (args.action && !args.recheck) el.scrollIntoView({block: 'nearest', inline: 'nearest'});
    const r = el.getBoundingClientRect();
    let left = r.left, top = r.top, right = r.right, bottom = r.bottom;
    const views = [];
    for (let node = el; node; node = node.ownerDocument.defaultView.frameElement) {
      const doc = node.ownerDocument, win = doc.defaultView;
      left = Math.max(0, left); top = Math.max(0, top);
      right = Math.min(win.innerWidth, right); bottom = Math.min(win.innerHeight, bottom);
      if (right <= left || bottom <= top) throw Error("Element is outside the viewport");
      const frame = win.frameElement;
      if (!frame) {
        // Input and capture coordinates follow the visual viewport, which a
        // pinch zoom moves away from the layout viewport these rects use.
        const scale = win.visualViewport?.scale ?? 1;
        if (Math.abs(scale - 1) > 0.01) throw Error("The page is pinch-zoomed. Ask the user to reset its zoom");
        if (args.action) views.push({node, x: 0, y: 0, sx: 1, sy: 1});
        break;
      }
      const bounds = frame.getBoundingClientRect(), sx = bounds.width / frame.offsetWidth, sy = bounds.height / frame.offsetHeight;
      if (!Number.isFinite(sx) || !Number.isFinite(sy) || sx <= 0 || sy <= 0) throw Error("Element is outside the viewport");
      // The child document starts at the frame's content box.
      const frameStyle = frame.ownerDocument.defaultView.getComputedStyle(frame);
      const x = bounds.left + (frame.clientLeft + parseFloat(frameStyle.paddingLeft)) * sx;
      const y = bounds.top + (frame.clientTop + parseFloat(frameStyle.paddingTop)) * sy;
      if (args.action) views.push({node, x, y, sx, sy});
      left = x + left * sx;
      right = x + right * sx;
      top = y + top * sy;
      bottom = y + bottom * sy;
    }
    // Parent clipping can shift the final center onto an overlay in a child.
    let clickX = left + (right - left) / 2, clickY = top + (bottom - top) / 2;
    for (let i = views.length - 1; i >= 0; i--) {
      const {node, x, y, sx, sy} = views[i];
      clickX = (clickX - x) / sx;
      clickY = (clickY - y) / sy;
      if (!node.contains(node.ownerDocument.elementFromPoint(clickX, clickY))) throw Error("Element is obscured");
    }
    return {x: left, y: top, w: right - left, h: bottom - top};
  }
  function focus(args) {
    const el = element(args.ref);
    el.focus({preventScroll:true});
    if (!el.contains(el.ownerDocument.activeElement)) return false;
    if (args.replace) {
      if (el.isContentEditable) {
        const range = el.ownerDocument.createRange();
        range.selectNodeContents(el);
        const selection = el.ownerDocument.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
      } else {
        if (typeof el.select !== 'function') return false;
        el.select();
      }
    }
    return true;
  }
  // Chromium's date and time inputs take no typed text. Set the value as
  // their picker does, then report the input to the page.
  function fillPicker(args) {
    const el = element(args.ref);
    const format = el.localName === 'input' && pickerFormats[el.type];
    if (!format) return false;
    el.focus({preventScroll:true});
    Object.getOwnPropertyDescriptor(el.ownerDocument.defaultView.HTMLInputElement.prototype, 'value').set.call(el, args.text);
    if (el.value !== args.text) throw Error(`Enter the ${el.type} value as ${format}`);
    el.dispatchEvent(new Event('input', {bubbles: true}));
    el.dispatchEvent(new Event('change', {bubbles: true}));
    return true;
  }
  function interact(args) {
    if (args.action === 'scroll') {
      const el = args.ref ? element(args.ref) : document.scrollingElement;
      el.scrollBy({left: args.x, top: args.y, behavior: 'instant'});
      return true;
    }
    const el = element(args.ref);
    if (!visible(el) || el.matches(':disabled,[aria-disabled=true]')) throw Error("Element is not available");
    if (args.action === 'select') {
      if (el.localName !== 'select' || el.multiple) throw Error("A single-select control is required");
      const option = Array.from(el.options).find(o => o.value === args.value && !o.matches(':disabled'));
      if (!option) throw Error("Option is unavailable");
      if (el.selectedIndex !== option.index) {
        el.selectedIndex = option.index;
        el.dispatchEvent(new Event('input', {bubbles:true, composed:true}));
        el.dispatchEvent(new Event('change', {bubbles:true}));
      }
      return true;
    }
    return checkedStateMatches(el, args.checked);
  }
  function checkedStateMatches(el, checked) {
    if (el.matches('input[type=checkbox],input[type=radio]')) return !el.indeterminate && el.checked === checked;
    if (!el.matches('[role=checkbox],[role=radio],[role=switch]')) throw Error("A checkable control is required");
    return el.getAttribute('aria-checked') === String(checked);
  }
  function condition(args) {
    const el = args.ref ? refs.get(args.ref)?.deref() : null;
    function containsText(root, depth = 0) {
      if (root?.body?.innerText.includes(args.text)) return true;
      return !!root && depth < 5 && Array.from(root.querySelectorAll('iframe')).slice(0, 32)
        .some(frame => visible(frame) && containsText(frame.contentDocument, depth + 1));
    }
    switch (args.condition) {
      case 'url': return location.href === args.text;
      case 'text_appears': return containsText(document);
      case 'text_disappears': return !containsText(document);
      case 'element_visible': return attached(el) && visible(el);
      case 'element_gone': return !attached(el) || !visible(el);
    }
    return false;
  }
  function expect(args) {
    if (args.url_changed && location.href === args.url) return false;
    if (args.text && !document.body?.innerText.includes(args.text)) return false;
    if (args.element_state) {
      const el = refs.get(args.ref)?.deref();
      if (args.element_state === 'removed') return !attached(el);
      if (!attached(el)) return false;
      return el.matches(':disabled,[aria-disabled=true]') === (args.element_state === 'disabled');
    }
    return true;
  }
  // Read rendered text in chunks so long documents stay within one reply. A
  // read from offset 0 lays out the text once; later chunks of the same root
  // reuse it, so their offsets stay consistent, until the page changes the
  // text or its address, as a single-page app moving to another route.
  const texts = new WeakMap();
  function text(args) {
    const root = args.scope ? element(args.scope) : document.body;
    let cached = root && args.offset ? texts.get(root) : undefined;
    if (cached && (cached.stale || cached.url !== location.href)) cached = undefined;
    if (!cached) {
      if (root) texts.get(root)?.observer.disconnect();
      const all = (root?.innerText || '').replace(/[ \t]+\n/g, '\n').replace(/\n{3,}/g, '\n\n');
      cached = {all, url: location.href, stale: false, observer: null};
      if (root) {
        const entry = cached;
        entry.observer = new MutationObserver(() => { entry.stale = true; entry.observer.disconnect(); });
        entry.observer.observe(root, {childList: true, characterData: true, subtree: true});
        texts.set(root, entry);
      }
    }
    const all = cached.all;
    const limit = 12000;
    let start = Math.min(Math.max(0, args.offset | 0), all.length);
    // Never split a surrogate pair at either end of the chunk.
    if (start > 0 && start < all.length && /[\uDC00-\uDFFF]/.test(all[start])) start--;
    let end = Math.min(all.length, start + limit);
    if (end < all.length && /[\uDC00-\uDFFF]/.test(all[end])) end--;
    return {title: clean(document.title, 250), url: location.href, text: all.slice(start, end),
      offset: start, total: all.length, nextOffset: end < all.length ? end : undefined};
  }
  let nextUploadDocument = 0;
  const uploadDocuments = new WeakMap();
  function fileInputTarget(ref) {
    const el = element(ref);
    if (!el.matches('input[type=file]:not(:disabled)')) return null;
    const doc = el.ownerDocument;
    if (!uploadDocuments.has(doc)) uploadDocuments.set(doc, ++nextUploadDocument);
    return {pageURL: location.href, frameURL: doc.URL, document: uploadDocuments.get(doc)};
  }
  return {snapshot, text, target, expect, focus: ref => focus({ref}), focusInput: focus, fillPicker, interact, condition,
    fileInputTarget,
    fileInput: (ref, approved) => {
      const actual = fileInputTarget(ref);
      return actual && actual.pageURL === approved.pageURL && actual.frameURL === approved.frameURL &&
        actual.document === approved.document ? element(ref) : null;
    },
    ready: () => ({title: document.title, url: location.href, ready: document.readyState === 'complete'})};
})();
