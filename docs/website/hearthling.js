// The desktop companion's 22 cubic segments, in its original 771 × 963 coordinates.
// Keep the feet on the cap as the crest, cheeks, and paws move independently.
const hero = document.querySelector(".hero");
const stage = document.querySelector(".stage");
const motion = matchMedia("(prefers-reduced-motion: reduce)");
const eyes = stage.querySelector("#eyes");
const body = stage.querySelector("#body");
const key = stage.querySelector("#key");
const face = stage.querySelector("#face");
const cap = stage.querySelector("#cap");
const symbols = stage.querySelector("#symbols");
let start = 0,
  jump = -5000,
  x = -16,
  y = -5,
  tx = x,
  ty = y;
let visible = false,
  frame;

function pose(time) {
  const t = motion.matches ? 0 : time / 1000;
  const age = (time - jump) / 1000;
  const phase = Math.min(1, Math.max(0, (age - 0.12) / 0.65));
  const hop = 4 * phase * (1 - phase);
  const press =
    Math.sin(Math.PI * Math.min(1, age / 0.22)) ** 2 +
    0.65 * Math.sin(Math.PI * Math.min(1, Math.max(0, (age - 0.7) / 0.22))) ** 2;
  const wave = Math.sin(t * 2.4);
  const rise = 13 * wave - 40 * press + 24 * hop;
  const lean = 8 * Math.sin(t * 1.95) + hop * 24;
  const swish = 28 * Math.sin(t * 3.25) + 10 * Math.sin(t * 5.25);
  const arm = 11 * wave + 115 * hop;
  cap.setAttribute("transform", "translate(0 " + 10 * press + ")");
  key.setAttribute("transform", "translate(0 " + -48 * hop + ") rotate(" + -7 * hop + " 300 240)");
  stage.querySelector("#contact").style.opacity = 1 - 0.78 * hop;
  const a = 18 * Math.sin(t * 3.9);
  const coords = [
    [137, 600],
    [156, 529],
    [181, 495],
    [181, 425],
    [181, 320, 0.13],
    [249, 221, 0.43],
    [350, 183, 0.57],
    [438, 147, 0.84],
    [518, 168, 1],
    [541, 76, 1],
    [581, 151, 1],
    [552, 247, 0.72],
    [464, 298, 0.37],
    [419, 323, 0.17],
    [389, 344],
    [389, 383],
    [389, 451],
    [488, 448],
    [489, 388],
    [489, 364],
    [461, 351],
    [439, 363],
    [458, 317, -0.21],
    [516, 335, -0.52],
    [550, 310, -0.76],
    [573, 293, -1],
    [575, 266, -1],
    [562, 243, -1],
    [678, 290, -1],
    [615, 401],
    [615, 480],
    [615, 519],
    [632, 561],
    [642, 600],
    [657, 659],
    [698, 678],
    [698, 721],
    [698, 760],
    [669, 772],
    [640, 736],
    [652, 815],
    [602, 871],
    [534, 909],
    [539, 946],
    [521, 963],
    [474, 963],
    [442, 963],
    [428, 957],
    [420, 939],
    [407, 910],
    [363, 910],
    [350, 939],
    [343, 957],
    [325, 963],
    [296, 963],
    [250, 963],
    [232, 947],
    [237, 909],
    [170, 875],
    [124, 813],
    [135, 736],
    [113, 771],
    [77, 761],
    [77, 721],
    [77, 678],
    [122, 658],
    [137, 600],
  ];
  const points = coords.map(([u, v, k = 0]) => {
    const w = Math.min(1, Math.max(0, (902 - v) / 300));
    const reach = Math.max(0, Math.abs(u - 386) - 262) / 50;
    const dx = lean * w + (k < 0 ? k * a : k * swish) + Math.sign(u - 386) * reach * arm * 0.19;
    const dy = -rise * w + k * 11 * Math.sin(t * 4.1) - arm * reach;
    return (u + dx).toFixed(1) + " " + (v + dy).toFixed(1);
  });
  body.setAttribute("d", "M" + points[0] + " C" + points.slice(1).join(" ") + "Z");
  const blink = Math.min(1, Math.abs((t % 4.6) - 2.2) * 8, Math.abs((t % 7.1) - 5.54) * 8);
  x += (tx - x) * 0.16;
  y += (ty - y) * 0.16;
  face.setAttribute("transform", "translate(" + (lean + x) + " " + (555 - rise + y) + ")");
  eyes.setAttribute("transform", "scale(1 " + Math.max(0.08, blink) + ")");
  eyes.style.opacity = hop > 0.38 ? 0 : 1;
  symbols.style.opacity = hop > 0.38 ? 1 : 0;
}
function animate(now) {
  if (now - start >= 1000 / 36) {
    start = now;
    pose(now);
  }
  if (!motion.matches && visible) frame = requestAnimationFrame(animate);
}
function sync() {
  cancelAnimationFrame(frame);
  if (motion.matches) pose(0);
  else if (visible) frame = requestAnimationFrame(animate);
}
new IntersectionObserver(([entry]) => {
  visible = entry.isIntersecting;
  sync();
}).observe(stage);
motion.addEventListener("change", sync);
hero.addEventListener("pointermove", (event) => {
  const rect = stage.getBoundingClientRect();
  if (!motion.matches) {
    stage.style.setProperty("--grid-x", (event.clientX - rect.left - rect.width / 2) * 0.018 + "px");
    stage.style.setProperty("--grid-y", (event.clientY - rect.top - rect.height / 2) * 0.018 + "px");
  }
  tx = 43 * Math.tanh((event.clientX - rect.left - rect.width / 2) / 210);
  ty = 28 * Math.tanh((event.clientY - rect.top - rect.height * 0.43) / 180);
});
hero.addEventListener("pointerleave", () => {
  stage.style.removeProperty("--grid-x");
  stage.style.removeProperty("--grid-y");
  tx = -16;
  ty = -5;
});
stage.addEventListener("click", () => {
  if (motion.matches) {
    eyes.style.opacity = eyes.style.opacity === "0" ? 1 : 0;
    symbols.style.opacity = 1 - eyes.style.opacity;
  } else if (performance.now() - jump > 920) jump = performance.now();
});
pose(0);
