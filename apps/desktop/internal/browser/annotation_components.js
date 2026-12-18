// Runs in the page's own world, where React keeps its records on elements.
// Everything it returns is page data.
function () {
  const own = (node) => {
    for (const key of Object.keys(node))
      if (key.startsWith("__reactFiber$") || key.startsWith("__reactInternalInstance$"))
        return node[key];
  };
  const named = (type) =>
    type && typeof type !== "string" &&
    (type.displayName || type.name || named(type.render) || named(type.type));
  const plumbing = /^(Fragment|Root|Routes|Route|Outlet|Suspense|Profiler)$|(Boundary|Router|Provider|Consumer|Context)$/;
  const components = [];
  let source, fiber;
  // Markup inserted by hand belongs to the nearest element React rendered.
  for (let node = this, i = 0; node && !fiber && i < 10; node = node.parentElement, i++)
    fiber = own(node);
  const origin = own(this)?._debugSource;
  if (typeof origin?.fileName === "string" && origin.lineNumber > 0)
    source = {
      file: origin.fileName.slice(0, 1024),
      line: Number(origin.lineNumber),
      column: Number(origin.columnNumber) || 0,
    };
  for (let i = 0; fiber && i < 40 && components.length < 6; fiber = fiber.return, i++) {
    const name = named(fiber.type);
    // One and two letter names are what a production build leaves behind.
    if (typeof name === "string" && name.length > 2 && !plumbing.test(name) && components[0] !== name)
      components.unshift(name.slice(0, 80));
  }
  return { components, source };
}
