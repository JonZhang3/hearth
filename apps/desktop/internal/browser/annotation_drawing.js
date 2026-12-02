// All geometry is expressed in CSS pixels of the captured viewport.
function annotationDrawing(parent, labels, theme, hasMarkOverlay) {
  const canvas = document.createElement("canvas");
  canvas.id = "canvas";
  parent.prepend(canvas);
  const g = canvas.getContext("2d");
  let photo,
    width,
    height,
    shapes = [],
    selected = -1,
    tool = "pen";
  let stroke = 4,
    color = "#ec7051",
    drag,
    past = [],
    future = [];
  let targets = [],
    serial = 1,
    redraw = 0;
  function invalidate() {
    if (!redraw)
      redraw = requestAnimationFrame(() => {
        redraw = 0;
        paint();
      });
  }
  const history = () => {
    past.push(shapes);
    shapes = shapes.slice();
    if (past.length > 32) past.shift();
    future = [];
  };
  function undo(from, to) {
    if (!from.length) return;
    to.push(shapes);
    shapes = from.pop();
    selected = -1;
    paint();
  }
  let editor;
  const textFont = (size) => "600 " + size + "px system-ui,sans-serif";

  function positionEditor() {
    if (!editor) return;
    const { input, shape } = editor;
    const { x, y, scale } = viewportTransform();
    if (!scale) return;
    const fontSize = shape.fontSize || 18;
    const anchor = shape.points[0];
    const left = x + anchor.x * scale;
    g.font = textFont(fontSize);
    const metrics = g.measureText(input.value || input.placeholder);
    Object.assign(input.style, {
      left: left + "px",
      top: y + anchor.y * scale + "px",
      fontSize: fontSize * scale + "px",
      lineHeight: (metrics.fontBoundingBoxAscent + metrics.fontBoundingBoxDescent) * scale + "px",
      width: Math.max(12, Math.min(innerWidth - left - 4, metrics.width * scale + 3)) + "px",
    });
  }
  function finishText() {
    if (!editor) return;
    const { input, shape, index } = editor;
    editor = null;
    input.remove();
    const text = input.value;
    if (text !== shape.text) {
      history();
      if (!text) {
        shapes.splice(index, 1);
        selected = -1;
      } else {
        selected = index;
        shapes[index] = { ...shape, text };
      }
    }
    invalidate();
  }
  function editText(shape, index) {
    const input = document.createElement("input");
    input.maxLength = 512;
    input.value = shape.text;
    input.placeholder = labels.text;
    input.ariaLabel = labels.text;
    input.className = "drawing-text";
    input.style.color = shape.color;
    editor = { input, shape, index };
    parent.append(input);
    positionEditor();
    invalidate();
    const previousFocus = parent.getRootNode().activeElement;
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
    input.oninput = positionEditor;
    input.onkeydown = (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter" || e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        finishText();
        previousFocus?.focus();
      }
    };
    input.onblur = finishText;
  }
  function remove() {
    finishText();
    if (selected < 0) return;
    history();
    shapes.splice(selected, 1);
    selected = -1;
    paint();
  }
  function bounds(s) {
    const xs = s.points.map((p) => p.x),
      ys = s.points.map((p) => p.y);
    let x = Math.min(...xs),
      y = Math.min(...ys),
      r = Math.max(...xs),
      b = Math.max(...ys);
    if (s.type === "text") {
      g.font = textFont(s.fontSize || 18);
      r = x + g.measureText(s.text).width;
      b = y + (s.fontSize || 18) * 1.25;
    }
    if (s.type === "step") {
      x -= 14;
      y -= 14;
      r += 14;
      b += 14;
    }
    return { x, y, r, b };
  }
  function arrowTips(shape) {
    const first = shape.points[0], end = shape.points.at(-1);
    const angle = Math.atan2(end.y - first.y, end.x - first.x);
    const length = Math.max(9, shape.width * 3);
    return [-0.5, 0.5].map(offset => ({
      x: end.x - length * Math.cos(angle + offset),
      y: end.y - length * Math.sin(angle + offset),
    }));
  }
  // Reuse stroke geometry between paints and pointer events until the mark moves.
  const paths = new WeakMap();
  function markPath(s) {
    const cached = paths.get(s);
    if (cached?.points === s.points && cached.count === s.points.length)
      return cached.path;
    const a = s.points[0], b = s.points.at(-1);
    const path = new Path2D();
    switch (s.type) {
      case "rect":
        path.rect(a.x, a.y, b.x - a.x, b.y - a.y);
        break;
      case "ellipse":
        path.ellipse(
          (a.x + b.x) / 2, (a.y + b.y) / 2,
          Math.abs(b.x - a.x) / 2, Math.abs(b.y - a.y) / 2,
          0, 0, 2 * Math.PI,
        );
        break;
      case "step":
        path.arc(a.x, a.y, 13, 0, 2 * Math.PI);
        break;
      default:
        path.moveTo(a.x, a.y);
        if (s.points.length === 1) path.lineTo(a.x + 0.01, a.y);
        for (let i = 1; i < s.points.length; i++) {
          const { x, y } = s.points[i];
          path.lineTo(x, y);
        }
        if (s.type === "arrow") {
          for (const tip of arrowTips(s)) {
            path.moveTo(b.x, b.y);
            path.lineTo(tip.x, tip.y);
          }
        }
    }
    paths.set(s, { path, points: s.points, count: s.points.length });
    return path;
  }
  function hitMark(point, tolerance) {
    g.save();
    g.resetTransform();
    g.lineCap = g.lineJoin = "round";
    const index = shapes.findLastIndex((shape) => {
      if (shape.type === "text") {
        const { x, y, r, b } = bounds(shape);
        return point.x >= x - tolerance && point.x <= r + tolerance &&
          point.y >= y - tolerance && point.y <= b + tolerance;
      }
      const path = markPath(shape);
      g.lineWidth = shape.width + 2 * tolerance;
      return (shape.type === "step" && g.isPointInPath(path, point.x, point.y)) ||
        g.isPointInStroke(path, point.x, point.y);
    });
    g.restore();
    return index;
  }
  function render(shape, highlighted) {
    const a = shape.points[0];
    g.font = textFont(shape.fontSize || 18);
    g.textBaseline = "top";
    g.textAlign = "left";
    g.fillStyle = shape.color;
    if (shape.type === "text") {
      g.fillText(shape.text, a.x, a.y);
      return;
    }
    const path = markPath(shape);
    g.lineCap = g.lineJoin = "round";
    if (highlighted) {
      g.strokeStyle = theme.accent || shape.color;
      g.lineWidth = (shape.type === "step" ? 0 : shape.width) + 4;
      g.globalAlpha = 0.55;
      g.stroke(path);
      g.globalAlpha = 1;
    }
    if (shape.type === "step") {
      g.fill(path);
      g.fillStyle = "white";
      g.textAlign = "center";
      g.textBaseline = "middle";
      g.fillText(String(shape.number), a.x, a.y);
    } else {
      g.strokeStyle = shape.color;
      g.lineWidth = shape.width;
      g.stroke(path);
    }
  }
  function paint(exporting = false) {
    if (!photo) return;
    g.setTransform(canvas.width / width, 0, 0, canvas.height / height, 0, 0);
    g.drawImage(photo, 0, 0, width, height);
    if (exporting || !hasMarkOverlay())
      targets.forEach((r, i) => {
        g.strokeStyle = theme.accent;
        g.lineWidth = 1;
        g.strokeRect(r.x, r.y, r.width, r.height);
        g.fillStyle = theme.accent;
        g.fillRect(r.x, r.y, 20, 21);
        g.fillStyle = theme["on-accent"] || "white";
        g.font = "600 14px system-ui";
        g.textAlign = "left";
        g.textBaseline = "top";
        g.fillText(String(i + 1), r.x + 5, r.y + 2);
      });
    shapes.forEach((shape, i) => {
      if (!exporting && editor?.index === i) return;
      render(shape, !exporting && i === selected && (!drag || drag.original));
    });
  }
  function viewportTransform() {
    const box = canvas.getBoundingClientRect();
    const scale = Math.min(box.width / width, box.height / height);
    return {
      scale,
      x: box.x + (box.width - width * scale) / 2,
      y: box.y + (box.height - height * scale) / 2,
    };
  }
  function point(e, { x, y, scale } = viewportTransform()) {
    return { x: (e.clientX - x) / scale, y: (e.clientY - y) / scale };
  }
  function inside(p) {
    return p.x >= 0 && p.y >= 0 && p.x <= width && p.y <= height;
  }
  function down(e) {
    finishText();
    const viewport = viewportTransform();
    const p = point(e, viewport);
    if (!inside(p)) return;
    const tolerance = 5 / viewport.scale;
    selected = hitMark(p, tolerance);
    if (selected >= 0) {
      drag = { start: p, original: shapes[selected].points, tolerance };
    } else if (tool !== "objects" && shapes.length < 256) {
      const shape = { type: tool, width: stroke, color, points: [p], text: "" };
      if (tool === "text") {
        shape.fontSize = 14 + stroke;
        editText(shape, shapes.length);
      } else {
        history();
        if (tool === "step") shape.number = serial++;
        selected = shapes.push(shape) - 1;
        if (tool !== "step") drag = { start: p };
      }
    }
    paint();
  }
  function move(e) {
    if (!drag || selected < 0) return;
    const p = point(e);
    if (drag.original && !drag.moved) {
      if (Math.hypot(p.x - drag.start.x, p.y - drag.start.y) < drag.tolerance)
        return;
      history();
      shapes[selected] = { ...shapes[selected] };
      drag.moved = true;
    }
    const shape = shapes[selected];
    if (drag.original) {
      shape.points = drag.original.map(({ x, y }) => ({
        x: x + p.x - drag.start.x,
        y: y + p.y - drag.start.y,
      }));
    } else if (shape.type === "pen") {
      if (
        shape.points.length < 4096 &&
        Math.hypot(p.x - shape.points.at(-1).x, p.y - shape.points.at(-1).y) > 0.6
      )
        shape.points.push(p);
    } else shape.points = [drag.start, p];
    invalidate();
  }
  function up(e) {
    if (e && drag) {
      move(e);
      if (drag.original && !drag.moved && shapes[selected]?.type === "text")
        editText(shapes[selected], selected);
    }
    drag = null;
  }

  return {
    cursor(e) {
      if (drag) return drag.original ? "grabbing" : "";
      if (!shapes.length || editor) return "";
      const viewport = viewportTransform();
      const p = point(e, viewport);
      return inside(p) && hitMark(p, 5 / viewport.scale) >= 0 ? "grab" : "";
    },
    setTheme(values) {
      theme = values;
      if (photo) invalidate();
    },
    async load(src, w, h, anchors) {
      const bytes = Uint8Array.from(atob(src), (c) => c.charCodeAt(0));
      const img = await createImageBitmap(
        new Blob([bytes], { type: "image/jpeg" }),
      );
      photo?.close();
      photo = img;
      width = w;
      height = h;
      canvas.width = img.width;
      canvas.height = img.height;
      targets = anchors;
      paint();
    },
    get marked() {
      return shapes.length > 0 || !!editor;
    },
    newMark() {
      finishText();
      drag = null;
      targets = [];
      shapes = [];
      past = [];
      future = [];
      selected = -1;
      serial = 1;
      paint();
    },
    snapshot() {
      return {
        version: 1,
        width,
        height,
        pixelScale: photo.width / width,
        targets,
        shapes,
        serial,
      };
    },
    recover(state) {
      shapes = state.shapes;
      serial = state.serial;
      selected = -1;
      past = [];
      future = [];
      paint();
    },
    reset() {
      finishText();
      drag = null;
      cancelAnimationFrame(redraw);
      redraw = 0;
      photo?.close();
      photo = null;
      shapes = [];
      past = [];
      future = [];
      selected = -1;
      serial = 1;
      canvas.width = canvas.height = 1;
    },
    configure(tint, weight) {
      color = tint;
      stroke = weight;
    },
    use(name) {
      const next = name === "shape" ? "rect" : name;
      if (next !== tool) {
        finishText();
        tool = next;
        invalidate();
      }
    },
    setTargets(anchors) {
      targets = anchors;
      paint();
    },
    show(active) {
      if (!active) finishText();
      canvas.hidden = !active;
      tool = active ? "pen" : "select";
    },
    undo(redo) {
      finishText();
      if (redo) undo(future, past);
      else undo(past, future);
    },
    down,
    move,
    up,
    remove,
    finishText,
    positionEditor,
    viewportRect(r) {
      const { x, y, scale } = viewportTransform();
      return {
        x: x + r.x * scale,
        y: y + r.y * scale,
        width: r.width * scale,
        height: r.height * scale,
      };
    },
    get ready() {
      return !!photo;
    },
    get notes() {
      return shapes
        .filter((s) => (s.type === "text" && s.text) || s.type === "step")
        .map((s) => (s.type === "text" ? s.text : String(s.number)));
    },
    export(forceViewport = false) {
      finishText();
      paint(true);
      const boxes = targets.map((r) => ({
        x: r.x,
        y: r.y,
        r: r.x + Math.max(r.width + 0.5, 20),
        b: r.y + Math.max(r.height + 0.5, 21),
      }));
      for (const shape of shapes) {
        const box = bounds(shape);
        if (shape.type === "arrow") {
          for (const { x, y } of arrowTips(shape)) {
            box.x = Math.min(box.x, x);
            box.y = Math.min(box.y, y);
            box.r = Math.max(box.r, x);
            box.b = Math.max(box.b, y);
          }
        }
        const pad = shape.type === "text" || shape.type === "step" ? 0 : shape.width / 2;
        boxes.push({ x: box.x - pad, y: box.y - pad, r: box.r + pad, b: box.b + pad });
      }
      let output = canvas;
      if (!forceViewport && boxes.length) {
        const x = Math.max(
            0,
            Math.floor(Math.min(...boxes.map((b) => b.x)) - 48),
          ),
          y = Math.max(0, Math.floor(Math.min(...boxes.map((b) => b.y)) - 48));
        const r = Math.min(
            width,
            Math.ceil(Math.max(...boxes.map((b) => b.r)) + 48),
          ),
          b = Math.min(
            height,
            Math.ceil(Math.max(...boxes.map((b) => b.b)) + 48),
          );
        if (
          r > x &&
          b > y &&
          (r - x) * (b - y) < width * height * 0.75 &&
          boxes.every(
            (v) => v.x >= 0 && v.y >= 0 && v.r <= width && v.b <= height,
          )
        ) {
          const sx = canvas.width / width,
            sy = canvas.height / height;
          output = document.createElement("canvas");
          output.width = Math.ceil((r - x) * sx);
          output.height = Math.ceil((b - y) * sy);
          output
            .getContext("2d")
            .drawImage(
              canvas,
              x * sx,
              y * sy,
              (r - x) * sx,
              (b - y) * sy,
              0,
              0,
              output.width,
              output.height,
            );
        }
      }
      const data = output.toDataURL("image/jpeg", 0.9).split(",")[1];
      paint();
      return data;
    },
  };
}
