// Draw a soft, low-resolution heat field. Only the fire moves, never the page content.
(() => {
  const canvas = document.querySelector("#download canvas");
  const ctx = canvas.getContext("2d");
  if (!ctx) return;

  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  const flameHeight = 1.75;
  const grid = new Float32Array(256 * 256);
  let seed = 319;
  for (let i = 0; i < grid.length; i++) {
    seed = (seed * 16807) % 2147483647;
    grid[i] = seed / 2147483647;
  }

  const sample = (x, y) => grid[((y & 255) << 8) + (x & 255)];
  const smooth = (v) => v * v * (3 - 2 * v);
  const mix = (a, b, t) => a + (b - a) * t;
  function noise(x, y) {
    const i = Math.floor(x),
      j = Math.floor(y);
    const u = smooth(x - i);
    return mix(
      mix(sample(i, j), sample(i + 1, j), u),
      mix(sample(i, j + 1), sample(i + 1, j + 1), u),
      smooth(y - j),
    );
  }

  let pixels,
    scale,
    frame,
    visible = false,
    last = 0;
  function draw(time) {
    const { width, height, data } = pixels;
    let index = 0;
    for (let row = 0; row < height; row++) {
      const y = (1 - row / height) / flameHeight;
      // Fade taller tips before they reach the section boundary.
      const fade = smooth(Math.min(1, (row / height) * 5));
      const flow = y - time * 0.32;
      for (let col = 0; col < width; col++) {
        const x = col * scale;
        // Carry fine eddies upward faster than the broad columns feeding them.
        const bend = noise(x * 1.6, flow * 5) - 0.5;
        const curl = noise(x * 3 + bend, flow * 10 - time) - 0.5;
        const u = x + (0.28 + 1.45 * y) * (bend + 0.48 * curl);
        const heat =
          0.29 * noise(u, flow * 1.4 + 40) +
          0.32 * noise(u * 3, flow * 2.8 + 10) +
          0.14 * noise(u * 6, flow * 5) -
          y -
          0.085;
        const edge = Math.max(0, Math.min(1, heat * 11 + 0.5));
        const core = Math.max(0, Math.min(1, (heat - 0.07) * 7));
        data[index++] = 255;
        data[index++] = 110 + 85 * core;
        data[index++] = 51 + 31 * core;
        data[index++] = fade * (1 - y) * (44 * smooth(edge) + 10 * core);
      }
    }
    ctx.putImageData(pixels, 0, 0);

    // A few embers outlive the tips and fade as they rise.
    ctx.fillStyle = "#ff823e";
    for (let i = 0; i < width / 12; i++) {
      const age = (time * (0.27 + grid[i] * 0.15) + grid[i + 80]) % 1;
      const x = width * grid[i + 100] + 5 * Math.sin(age * 6 + i);
      const y = height * (0.88 - age * (0.4 + 0.32 * grid[i + 40]));
      ctx.globalAlpha = 0.31 * Math.sin(Math.PI * age);
      ctx.beginPath();
      ctx.ellipse(x, y, 0.45, 0.9, Math.cos(i + age * 6) * 0.5, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.globalAlpha = 1;
  }

  function tick(now) {
    if (now - last >= 1000 / 24) {
      draw(now / 1000);
      last = now;
    }
    frame = requestAnimationFrame(tick);
  }

  function sync() {
    cancelAnimationFrame(frame);
    if (!visible || !pixels || document.hidden) return;
    if (reduced.matches) draw(0);
    else frame = requestAnimationFrame(tick);
  }
  new ResizeObserver(([entry]) => {
    const { width, height } = entry.contentRect;
    canvas.width = Math.max(1, Math.min(520, Math.round(width / 3)));
    canvas.height = Math.max(1, Math.round(height / 3));
    scale = Math.max(6, width / 138) / canvas.width;
    pixels = ctx.createImageData(canvas.width, canvas.height);
    sync();
  }).observe(canvas);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    sync();
  }).observe(canvas);
  reduced.addEventListener("change", sync);
  document.addEventListener("visibilitychange", sync);
})();
