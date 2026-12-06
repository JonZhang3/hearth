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
      const cursor = doc.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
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
    if (args.type && (!el.matches('textarea,input:not([type=button],[type=submit],[type=checkbox],[type=radio],[type=file],[type=hidden],[type=range],[type=color]),[contenteditable]') || el.readOnly ||
        (el.hasAttribute('contenteditable') && !el.isContentEditable))) throw Error("Element is not editable");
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
        if (args.action) views.push({node, x: 0, y: 0, sx: 1, sy: 1});
        break;
      }
      const bounds = frame.getBoundingClientRect(), sx = bounds.width / frame.offsetWidth, sy = bounds.height / frame.offsetHeight;
      if (!Number.isFinite(sx) || !Number.isFinite(sy) || sx <= 0 || sy <= 0) throw Error("Element is outside the viewport");
      const x = bounds.left + frame.clientLeft * sx, y = bounds.top + frame.clientTop * sy;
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
  let nextUploadDocument = 0;
  const uploadDocuments = new WeakMap();
  function fileInputTarget(ref) {
    const el = element(ref);
    if (!el.matches('input[type=file]:not(:disabled)')) return null;
    const doc = el.ownerDocument;
    if (!uploadDocuments.has(doc)) uploadDocuments.set(doc, ++nextUploadDocument);
    return {pageURL: location.href, frameURL: doc.URL, document: uploadDocuments.get(doc)};
  }
  return {snapshot, target, expect, focus: ref => focus({ref}), focusInput: focus, interact, condition,
    fileInputTarget,
    fileInput: (ref, approved) => {
      const actual = fileInputTarget(ref);
      return actual && actual.pageURL === approved.pageURL && actual.frameURL === approved.frameURL &&
        actual.document === approved.document ? element(ref) : null;
    },
    ready: () => ({title: document.title, url: location.href, ready: document.readyState === 'complete'})};
})();
