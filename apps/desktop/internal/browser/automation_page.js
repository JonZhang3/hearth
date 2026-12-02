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
    if (!el?.isConnected) throw Error("stale_ref");
    return el;
  }
  const interactive = 'button,input,textarea,select,a[href],summary,[role],[contenteditable]:not([contenteditable="false"]),[tabindex]';
  const regions = 'main,nav,section,article,form,fieldset,dialog,aside,[role=region],[role=dialog]';
  const compact = [interactive, regions, 'h1,h2,h3,h4,h5,h6,label,legend,p,li,[aria-live]'].join(',');
  const clean = (s, cap = 180) => (s || '').replace(/\s+/g, ' ').trim().slice(0, cap);
  function visible(el) {
    const style = getComputedStyle(el);
    return el.getClientRects().length && style.visibility === 'visible' && !el.closest('[aria-hidden=true],[inert]');
  }
  function snapshot(args) {
    for (const [id, ref] of refs) if (!ref.deref()?.isConnected) refs.delete(id);
    const root = args.scope ? element(args.scope) : document.body;
    if (!root) return {title: document.title, url: location.href, items: [], truncated: false};
    const max = args.full ? 180 : 85;
    const items = [];
    let truncated = false;
    const candidates = args.full ? '*' : compact;
    const cursor = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
    let inspected = 0;
    for (let el = root; el; el = cursor.nextNode()) {
      if (++inspected > 10000) { truncated = true; break; }
      if (!el.matches(candidates) || !visible(el)) continue;
      const attr = (name) => el.getAttribute(name);
      const action = el.matches(interactive);
      const region = el.matches(regions);
      if (!region && !action && el.childElementCount && !el.matches(compact)) continue;
      const tag = el.localName;
      const labelled = attr('aria-labelledby')?.split(/\s+/).map(id => document.getElementById(id)?.innerText).join(' ');
      const text = clean(attr('aria-label') || labelled || [...(el.labels || [])].map(label => label.innerText).join(' ') ||
        attr('alt') || attr('placeholder') || (region ? el.querySelector('h1,h2,h3,h4,h5,h6,legend')?.innerText : el.innerText) || attr('title'));
      if (!text && !action && !region) continue;
      if (items.length >= max) { truncated = true; break; }
      const parent = el.parentElement?.closest(regions);
      const area = parent && clean(parent.getAttribute('aria-label') || parent.querySelector('h1,h2,h3,h4,h5,h6,legend')?.innerText, 100);
      items.push({id: reference(el), role: clean(attr('role') || (tag === 'input' ? el.type || tag : tag), 40),
        text, area: area || undefined, disabled: el.matches(':disabled,[aria-disabled=true]') || undefined});
    }
    return {title: clean(document.title, 250), url: location.href, items, truncated};
  }
  function target(args) {
    const el = element(args.ref);
    if (!visible(el) || (args.action && el.matches(':disabled,[aria-disabled=true]'))) throw Error("Element is not available");
    if (args.type && (!el.matches('textarea,input:not([type=button],[type=submit],[type=checkbox],[type=radio],[type=file],[type=hidden],[type=range],[type=color]),[contenteditable]') || el.readOnly ||
        (el.hasAttribute('contenteditable') && !el.isContentEditable))) throw Error("Element is not editable");
    if (args.action) el.scrollIntoView({block: 'nearest', inline: 'nearest'});
    const r = el.getBoundingClientRect();
    const x = Math.max(0, r.left);
    const y = Math.max(0, r.top);
    const w = Math.min(innerWidth, r.right) - x;
    const h = Math.min(innerHeight, r.bottom) - y;
    if (w <= 0 || h <= 0) throw Error("Element is outside the viewport");
    if (args.action && !el.contains(document.elementFromPoint(x+w/2, y+h/2))) throw Error("Element is obscured");
    return {x, y, w, h};
  }
  function expect(args) {
    if (args.url_changed && location.href === args.url) return false;
    if (args.text && !document.body?.innerText.includes(args.text)) return false;
    if (args.element_state) {
      const el = refs.get(args.ref)?.deref();
      if (args.element_state === 'removed') return !el?.isConnected;
      if (!el?.isConnected) return false;
      return el.matches(':disabled,[aria-disabled=true]') === (args.element_state === 'disabled');
    }
    return true;
  }
  return {snapshot, target, expect, focus: ref => { const el = element(ref); el.focus({preventScroll:true}); return el.contains(document.activeElement); }, ready: () => ({title: document.title, url: location.href, ready: document.readyState === 'complete'})};
})();
