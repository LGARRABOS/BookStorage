// Physical library — WebGL bookcase (three.js, vendored under /static/lib/three).
//
// createLibraryScene(container, options) builds a real 3D piece of furniture from
// the shelves / placements returned by /api/library/furniture/{id}:
//   - shelves are stacked rows (first shelf on top), each split in `case_count` cubbies;
//   - `books_per_case` sizes the cubby width (≈ how many tomes fit side by side);
//   - every placement is a book standing in its cubby, spine facing the viewer,
//     with the series title and tome number painted on the spine.
//
// Units are centimetres. The scene renders on demand (only when something moves).

import * as THREE from "/static/lib/three/three.module.min.js";
import { OrbitControls } from "/static/lib/three/OrbitControls.js";

const BOARD = 1.8; // board thickness
const DEPTH = 39; // carcass depth
const ROW_H = 33; // inner height of a row
const PLINTH = 5;
const BACK = 0.6;
const CUBBY_MIN_W = 22;

// Muted spine palette: readable in a dark scene, coherent with the indigo accent.
const SPINE_PALETTE = [
  "#3949ab", "#c4572f", "#2e7d5b", "#a23b72", "#d08a2c", "#2f6fa8",
  "#b8323f", "#5f8f3e", "#7b4fa6", "#25808a", "#e0b84f", "#8c3b3b",
  "#5a6f8c", "#d9cfb8", "#7a5640", "#b5a03a", "#4a5560", "#1f2a38",
];

const BOOK_DIMS = {
  manga: { h: 18, d: 11.5, t: 1.6 },
  bd: { h: 30, d: 22.5, t: 1.1 },
};

function hashStr(s) {
  let h = 2166136261;
  const str = String(s || "");
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h;
}

function seriesKey(title) {
  return String(title || "")
    .trim()
    .toLowerCase()
    .split(/\s*[—–|:]\s*/)[0];
}

// Colours are assigned per series within one piece of furniture, in title order,
// stepping through the palette so neighbouring series get contrasting hues.
function assignSeriesColors(placements) {
  const keys = Array.from(
    new Set(
      (placements || []).map(function (p) {
        return seriesKey(p.title);
      })
    )
  ).sort();
  const map = new Map();
  const offset = keys.length ? hashStr(keys.join("|")) % SPINE_PALETTE.length : 0;
  keys.forEach(function (k, i) {
    map.set(k, SPINE_PALETTE[(offset + i * 7) % SPINE_PALETTE.length]);
  });
  return map;
}

function luminance(hex) {
  const c = new THREE.Color(hex);
  return 0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b;
}

function mulberry32(seed) {
  let a = seed >>> 0;
  return function () {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function caseCode(label, caseNum) {
  return String(label || "?").charAt(0).toUpperCase() + caseNum;
}

function clampBooks(n) {
  n = parseInt(n, 10);
  if (isNaN(n)) return 8;
  return Math.max(2, Math.min(120, n));
}

function shelfOrder(a, b) {
  if ((a.sort_order || 0) !== (b.sort_order || 0)) return (a.sort_order || 0) - (b.sort_order || 0);
  return String(a.label).localeCompare(String(b.label));
}

/* ---------- procedural textures ---------- */

function makeWoodCanvas(base, seed) {
  const c = document.createElement("canvas");
  c.width = 512;
  c.height = 512;
  const g = c.getContext("2d");
  const rnd = mulberry32(seed);
  g.fillStyle = base;
  g.fillRect(0, 0, 512, 512);
  // Long grain lines running along X.
  for (let i = 0; i < 220; i++) {
    const y0 = rnd() * 512;
    const amp = 2 + rnd() * 6;
    const freq = 0.004 + rnd() * 0.01;
    const phase = rnd() * Math.PI * 2;
    const dark = rnd() < 0.75;
    g.strokeStyle = dark
      ? "rgba(30, 16, 6, " + (0.05 + rnd() * 0.12) + ")"
      : "rgba(255, 220, 170, " + (0.03 + rnd() * 0.06) + ")";
    g.lineWidth = 0.6 + rnd() * 2.2;
    g.beginPath();
    for (let x = 0; x <= 512; x += 8) {
      const y = y0 + Math.sin(x * freq + phase) * amp;
      if (x === 0) g.moveTo(x, y);
      else g.lineTo(x, y);
    }
    g.stroke();
  }
  // A few knots.
  for (let k = 0; k < 3; k++) {
    const kx = rnd() * 512;
    const ky = rnd() * 512;
    for (let r = 14; r > 2; r -= 3) {
      g.strokeStyle = "rgba(40, 20, 8, 0.12)";
      g.lineWidth = 1.2;
      g.beginPath();
      g.ellipse(kx, ky, r * 2.4, r, 0, 0, Math.PI * 2);
      g.stroke();
    }
  }
  return c;
}

function canvasTexture(canvas, renderer, opts) {
  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.anisotropy = Math.min(8, renderer.capabilities.getMaxAnisotropy());
  if (opts && opts.repeat) {
    tex.wrapS = THREE.RepeatWrapping;
    tex.wrapT = THREE.RepeatWrapping;
  }
  if (opts && opts.rotate) {
    tex.center.set(0.5, 0.5);
    tex.rotation = Math.PI / 2;
  }
  return tex;
}

function fitFont(g, text, maxW, size, minSize, weight, family) {
  let s = size;
  g.font = weight + " " + s + "px " + family;
  while (g.measureText(text).width > maxW && s > minSize) {
    s -= 1;
    g.font = weight + " " + s + "px " + family;
  }
  if (g.measureText(text).width <= maxW) return text;
  let t = text;
  while (t.length > 1 && g.measureText(t + "…").width > maxW) t = t.slice(0, -1);
  return t + "…";
}

function makeSpineCanvas(title, volume, color, thickness, height) {
  const cw = 64;
  const ch = Math.max(256, Math.min(1024, Math.round((cw * height) / Math.max(0.6, thickness))));
  const c = document.createElement("canvas");
  c.width = cw;
  c.height = ch;
  const g = c.getContext("2d");
  const light = luminance(color) > 0.55;
  const ink = light ? "#1f2430" : "#f8f5ee";

  g.fillStyle = color;
  g.fillRect(0, 0, cw, ch);
  // Rounded-spine shading.
  const shade = g.createLinearGradient(0, 0, cw, 0);
  shade.addColorStop(0, "rgba(255,255,255,0.18)");
  shade.addColorStop(0.35, "rgba(255,255,255,0.04)");
  shade.addColorStop(0.7, "rgba(0,0,0,0.06)");
  shade.addColorStop(1, "rgba(0,0,0,0.32)");
  g.fillStyle = shade;
  g.fillRect(0, 0, cw, ch);
  // Publisher-style bands.
  g.fillStyle = light ? "rgba(0,0,0,0.14)" : "rgba(255,255,255,0.16)";
  g.fillRect(0, Math.round(ch * 0.035), cw, Math.max(3, Math.round(ch * 0.012)));
  g.fillRect(0, Math.round(ch * 0.8), cw, Math.max(3, Math.round(ch * 0.008)));

  // Tome number in a small cartouche near the bottom.
  if (volume) {
    const boxW = cw * 0.78;
    const boxY = ch * 0.84;
    const boxH = Math.min(ch * 0.11, cw * 0.82);
    g.fillStyle = light ? "rgba(255,255,255,0.65)" : "rgba(0,0,0,0.28)";
    g.fillRect((cw - boxW) / 2, boxY, boxW, boxH);
    g.fillStyle = ink;
    g.textAlign = "center";
    g.textBaseline = "middle";
    const label = String(volume);
    fitFont(g, label, boxW * 0.9, Math.round(cw * 0.56), 12, "800", "system-ui, sans-serif");
    g.fillText(label, cw / 2, boxY + boxH / 2 + 1);
  }

  // Title, written bottom-to-top like French spines.
  const text = String(title || "").trim();
  if (text) {
    g.save();
    g.translate(cw / 2, ch * 0.43);
    g.rotate(-Math.PI / 2);
    g.fillStyle = ink;
    g.textAlign = "center";
    g.textBaseline = "middle";
    const shown = fitFont(g, text, ch * 0.7, Math.round(cw * 0.5), Math.round(cw * 0.3), "700", "system-ui, sans-serif");
    g.fillText(shown, 0, 1);
    g.restore();
  }
  return c;
}

function makeLabelCanvas(text) {
  const c = document.createElement("canvas");
  c.width = 160;
  c.height = 56;
  const g = c.getContext("2d");
  g.fillStyle = "#ece3cf";
  g.fillRect(0, 0, 160, 56);
  g.strokeStyle = "rgba(60,40,20,0.35)";
  g.lineWidth = 3;
  g.strokeRect(1.5, 1.5, 157, 53);
  g.fillStyle = "#2b2118";
  g.font = "800 38px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace";
  g.textAlign = "center";
  g.textBaseline = "middle";
  g.fillText(text, 80, 30);
  return c;
}

function makeRowBadgeCanvas(text) {
  const c = document.createElement("canvas");
  c.width = 128;
  c.height = 128;
  const g = c.getContext("2d");
  g.fillStyle = "rgba(15, 23, 42, 0.86)";
  g.beginPath();
  g.arc(64, 64, 58, 0, Math.PI * 2);
  g.fill();
  g.strokeStyle = "rgba(165, 180, 252, 0.75)";
  g.lineWidth = 5;
  g.stroke();
  g.fillStyle = "#c7d2fe";
  g.font = "800 66px system-ui, sans-serif";
  g.textAlign = "center";
  g.textBaseline = "middle";
  g.fillText(text, 64, 68);
  return c;
}

/* ---------- layout ---------- */

// A shelf may carry a `layout` set in the editor ({y, h, cases: [{x, w}]}, cm) so the
// drawing matches the real piece of furniture; otherwise rows are stacked evenly.
function validLayout(s) {
  const l = s && s.layout;
  if (!l || !Array.isArray(l.cases) || !l.cases.length) return null;
  if (!isFinite(l.y) || !isFinite(l.h) || l.h <= 0) return null;
  for (const c of l.cases) {
    if (!c || !isFinite(c.x) || !isFinite(c.w) || c.w <= 0) return null;
  }
  return l;
}

function casesFromLayout(l, cc) {
  if (l.cases.length === cc) {
    return l.cases.map(function (c, i) {
      return { caseNum: i + 1, xLeft: c.x, xRight: c.x + c.w, w: c.w };
    });
  }
  // The cubby count changed since the layout was saved: spread them over the same span.
  let x0 = Infinity;
  let x1 = -Infinity;
  l.cases.forEach(function (c) {
    x0 = Math.min(x0, c.x);
    x1 = Math.max(x1, c.x + c.w);
  });
  const w = Math.max(4, (x1 - x0 - (cc - 1) * BOARD) / cc);
  const out = [];
  for (let c = 1; c <= cc; c++) {
    const xl = x0 + (c - 1) * (w + BOARD);
    out.push({ caseNum: c, xLeft: xl, xRight: xl + w, w: w });
  }
  return out;
}

function computeLayout(shelves) {
  const rows = shelves.slice().sort(shelfOrder);
  let innerW = 0;
  rows.forEach(function (s) {
    const cc = Math.max(1, s.case_count | 0);
    const need = Math.max(CUBBY_MIN_W, clampBooks(s.books_per_case) * 1.75 + 2);
    innerW = Math.max(innerW, cc * need + (cc - 1) * BOARD);
  });
  if (!innerW) innerW = 4 * CUBBY_MIN_W;
  const defaultH = PLINTH + rows.length * ROW_H + (rows.length + 1) * BOARD;

  // Rows placed by hand; rows without a layout yet (e.g. just added) go on top of them.
  let custom = false;
  let stackY = 0;
  let customMinX = Infinity;
  let customMaxX = -Infinity;
  rows.forEach(function (s) {
    const l = validLayout(s);
    if (!l) return;
    custom = true;
    stackY = Math.max(stackY, l.y + l.h + BOARD);
    l.cases.forEach(function (c) {
      customMinX = Math.min(customMinX, c.x);
      customMaxX = Math.max(customMaxX, c.x + c.w);
    });
  });
  const stackCx = custom ? (customMinX + customMaxX) / 2 : 0;

  const out = [];
  rows.forEach(function (s, i) {
    const cc = Math.max(1, s.case_count | 0);
    const l = validLayout(s);
    if (l) {
      out.push({ shelf: s, yBottom: l.y, h: l.h, cases: casesFromLayout(l, cc), custom: true });
      return;
    }
    const cubbyW = (innerW - (cc - 1) * BOARD) / cc;
    let yBottom;
    let x0 = -innerW / 2;
    if (custom) {
      yBottom = stackY;
      stackY += ROW_H + BOARD;
      x0 += stackCx;
    } else {
      // Row 0 is the top row.
      yBottom = defaultH - BOARD - (i + 1) * ROW_H - i * BOARD;
    }
    const cases = [];
    for (let c = 1; c <= cc; c++) {
      const xLeft = x0 + (c - 1) * (cubbyW + BOARD);
      cases.push({ caseNum: c, xLeft: xLeft, xRight: xLeft + cubbyW, w: cubbyW });
    }
    out.push({ shelf: s, yBottom: yBottom, h: ROW_H, cases: cases, custom: false });
  });

  // Carcass = bounding box of every cubby, standing on the floor.
  let minX = Infinity;
  let maxX = -Infinity;
  let top = PLINTH + BOARD;
  out.forEach(function (row) {
    row.cases.forEach(function (c) {
      minX = Math.min(minX, c.xLeft);
      maxX = Math.max(maxX, c.xRight);
    });
    top = Math.max(top, row.yBottom + row.h);
  });
  if (!out.length) {
    minX = -innerW / 2;
    maxX = innerW / 2;
    top = defaultH - BOARD;
  }
  minX -= BOARD;
  maxX += BOARD;
  const W = maxX - minX;
  const H = top + BOARD;
  return { W: W, H: H, innerW: W - 2 * BOARD, minX: minX, maxX: maxX, cx: (minX + maxX) / 2, rows: out };
}

// Plain-object copy of the current drawing, used as the starting point of a manual layout.
function layoutSnapshot(row) {
  return {
    y: round1(row.yBottom),
    h: round1(row.h),
    cases: row.cases.map(function (c) {
      return { x: round1(c.xLeft), w: round1(c.w) };
    }),
  };
}

function round1(v) {
  return Math.round(v * 10) / 10;
}

/* ---------- scene ---------- */

export function createLibraryScene(container, options) {
  const opts = options || {};
  const interactive = opts.interactive !== false;

  const canvasProbe = document.createElement("canvas");
  if (!(canvasProbe.getContext("webgl2") || canvasProbe.getContext("webgl"))) {
    throw new Error("WebGL unavailable");
  }

  const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.outputColorSpace = THREE.SRGBColorSpace;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.05;
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = THREE.PCFSoftShadowMap;
  renderer.setClearColor(0x000000, 0);

  container.innerHTML = "";
  container.classList.add("library-3d-host");
  renderer.domElement.className = "library-3d-canvas";
  container.appendChild(renderer.domElement);

  const tooltip = document.createElement("div");
  tooltip.className = "library-3d-tooltip";
  tooltip.hidden = true;
  container.appendChild(tooltip);

  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(32, 1, 5, 5000);

  // Lighting: soft room light + warm key light casting shadows inside the cubbies.
  scene.add(new THREE.HemisphereLight(0xe6ebff, 0x3a2a1c, 1.1));
  const key = new THREE.DirectionalLight(0xfff1dc, 2.4);
  key.castShadow = true;
  key.shadow.mapSize.set(2048, 2048);
  key.shadow.bias = -0.0004;
  key.shadow.normalBias = 0.04;
  scene.add(key);
  scene.add(key.target);
  const fill = new THREE.DirectionalLight(0xc7d2fe, 0.55);
  scene.add(fill);

  const ground = new THREE.Mesh(
    new THREE.CircleGeometry(1, 64),
    new THREE.ShadowMaterial({ opacity: 0.38 })
  );
  ground.rotation.x = -Math.PI / 2;
  ground.receiveShadow = true;
  scene.add(ground);

  const controls = new OrbitControls(camera, renderer.domElement);
  controls.enableDamping = true;
  controls.dampingFactor = 0.08;
  controls.screenSpacePanning = true;
  controls.rotateSpeed = 0.7;
  controls.zoomSpeed = 0.9;
  controls.minAzimuthAngle = -Math.PI * 0.42;
  controls.maxAzimuthAngle = Math.PI * 0.42;
  controls.minPolarAngle = Math.PI * 0.28;
  controls.maxPolarAngle = Math.PI * 0.56;
  controls.touches = { ONE: THREE.TOUCH.ROTATE, TWO: THREE.TOUCH.DOLLY_PAN };

  // Shared materials.
  const woodTex = canvasTexture(makeWoodCanvas("#6e4a2c", 7), renderer, { repeat: true });
  const woodTexV = canvasTexture(makeWoodCanvas("#6e4a2c", 7), renderer, { repeat: true, rotate: true });
  const backTex = canvasTexture(makeWoodCanvas("#3b2717", 21), renderer, { repeat: true, rotate: true });
  const woodMat = new THREE.MeshStandardMaterial({ map: woodTex, roughness: 0.62, metalness: 0.02 });
  const woodMatV = new THREE.MeshStandardMaterial({ map: woodTexV, roughness: 0.62, metalness: 0.02 });
  const backMat = new THREE.MeshStandardMaterial({ map: backTex, roughness: 0.85 });
  const pagesMat = new THREE.MeshStandardMaterial({ color: 0xeee6d3, roughness: 0.95 });
  const hiFillMat = new THREE.MeshBasicMaterial({
    color: 0x818cf8,
    transparent: true,
    opacity: 0.16,
    depthWrite: false,
  });
  const hiLineMat = new THREE.LineBasicMaterial({ color: 0xa5b4fc, transparent: true, opacity: 0.95 });
  const hoverLineMat = new THREE.LineBasicMaterial({ color: 0xa5b4fc, transparent: true, opacity: 0.45 });
  const hitMat = new THREE.MeshBasicMaterial({ transparent: true, opacity: 0, depthWrite: false, colorWrite: false });

  // Caches keep spine/label textures across rebuilds (the panel reloads data often).
  let textureCache = new Map();
  let usedKeys = new Set();
  function cachedTexture(key, make) {
    usedKeys.add(key);
    let t = textureCache.get(key);
    if (!t) {
      t = canvasTexture(make(), renderer);
      textureCache.set(key, t);
    }
    return t;
  }
  const coverMatCache = new Map();
  function coverMaterial(color) {
    let m = coverMatCache.get(color);
    if (!m) {
      m = new THREE.MeshStandardMaterial({
        color: new THREE.Color(color).multiplyScalar(0.82),
        roughness: 0.55,
      });
      coverMatCache.set(color, m);
    }
    return m;
  }

  let seriesColors = new Map();
  function colorFor(title) {
    return (
      seriesColors.get(seriesKey(title)) ||
      SPINE_PALETTE[hashStr(seriesKey(title)) % SPINE_PALETTE.length]
    );
  }

  let furniture = null;
  let layout = null;
  let hitBoxes = [];
  let badges = [];
  let books = [];
  let caseIndex = new Map();
  let active = null;
  let hoverKey = null;
  let selectedFx = null;
  let hoverFx = null;
  let needsRender = true;
  let fitDistance = 200;
  let disposed = false;
  let firstFit = true;
  let arrange = false; // editor: drag rows and cubbies to match the real furniture
  let arrangeTarget = "case"; // "case" | "shelf"
  let lastShelves = [];
  let lastPlacements = [];
  let rebuildPending = false;

  function disposeGroup(group) {
    group.traverse(function (o) {
      if (o.geometry) o.geometry.dispose();
      if (o.material && o.material.userData && o.material.userData.owned) o.material.dispose();
    });
  }

  function addBoard(group, w, h, d, x, y, z, vertical) {
    const m = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), vertical ? woodMatV : woodMat);
    m.position.set(x, y, z);
    m.castShadow = true;
    m.receiveShadow = true;
    group.add(m);
    return m;
  }

  function buildFurniture(shelves, placements) {
    layout = computeLayout(shelves);
    seriesColors = assignSeriesColors(placements);
    const W = layout.W;
    const H = layout.H;
    const innerW = layout.innerW;
    const cx0 = layout.cx;
    const group = new THREE.Group();

    // Carcass.
    addBoard(group, BOARD, H, DEPTH, layout.minX + BOARD / 2, H / 2, 0, true);
    addBoard(group, BOARD, H, DEPTH, layout.maxX - BOARD / 2, H / 2, 0, true);
    addBoard(group, W, BOARD, DEPTH, cx0, H - BOARD / 2, 0, false);
    const plinth = addBoard(group, innerW, PLINTH, DEPTH - 3, cx0, PLINTH / 2, -1.5, false);
    plinth.material = backMat;
    const back = new THREE.Mesh(new THREE.BoxGeometry(innerW, H - BOARD - PLINTH, BACK), backMat);
    back.position.set(cx0, PLINTH + (H - BOARD - PLINTH) / 2, -DEPTH / 2 + BACK / 2);
    back.receiveShadow = true;
    group.add(back);

    hitBoxes = [];
    badges = [];
    books = [];
    caseIndex = new Map();

    const byCase = new Map();
    (placements || []).forEach(function (p) {
      const k = p.shelf_id + ":" + p.case_num;
      if (!byCase.has(k)) byCase.set(k, []);
      byCase.get(k).push(p);
    });

    // A board already drawn at this height (another row's floor or the carcass top)?
    function boardAt(y, x0, x1, self) {
      if (Math.abs(H - BOARD / 2 - y) < BOARD) return true;
      return layout.rows.some(function (r) {
        if (r === self) return false;
        const rx0 = r.cases[0].xLeft;
        const rx1 = r.cases[r.cases.length - 1].xRight;
        return Math.abs(r.yBottom - BOARD / 2 - y) < BOARD && rx0 <= x0 + BOARD && rx1 >= x1 - BOARD;
      });
    }

    layout.rows.forEach(function (row) {
      const yb = row.yBottom;
      const rh = row.h;
      let rx0 = Infinity;
      let rx1 = -Infinity;
      row.cases.forEach(function (c) {
        rx0 = Math.min(rx0, c.xLeft);
        rx1 = Math.max(rx1, c.xRight);
      });
      const boardW = rx1 - rx0 + 2 * BOARD - 0.02;
      const rcx = (rx0 + rx1) / 2;
      // Bottom board of this row, plus a top board when nothing closes it already.
      addBoard(group, boardW, BOARD, DEPTH, rcx, yb - BOARD / 2, 0, false);
      if (!boardAt(yb + rh + BOARD / 2, rx0, rx1, row)) {
        addBoard(group, boardW, BOARD, DEPTH, rcx, yb + rh + BOARD / 2, 0, false);
      }
      // Vertical dividers on both sides of every cubby (shared when cubbies touch).
      const posts = [];
      row.cases.forEach(function (c) {
        posts.push(c.xLeft - BOARD / 2, c.xRight + BOARD / 2);
      });
      posts.sort(function (a, b) { return a - b; });
      let last = -Infinity;
      posts.forEach(function (x) {
        if (x - last < BOARD * 0.6) return;
        last = x;
        if (Math.abs(x - (layout.minX + BOARD / 2)) < BOARD * 0.6) return;
        if (Math.abs(x - (layout.maxX - BOARD / 2)) < BOARD * 0.6) return;
        addBoard(group, BOARD, rh, DEPTH - BACK, x, yb + rh / 2, BACK / 2, true);
      });

      // Row badge on the left.
      const badge = new THREE.Sprite(
        new THREE.SpriteMaterial({
          map: cachedTexture("row:" + row.shelf.label, function () {
            return makeRowBadgeCanvas(String(row.shelf.label || "?").charAt(0).toUpperCase());
          }),
          depthTest: true,
        })
      );
      badge.material.userData.owned = true;
      badge.scale.set(6, 6, 1);
      badge.position.set(Math.min(rx0, layout.minX) - 5, yb + rh / 2, DEPTH / 2 - 4);
      badge.userData = { shelfId: row.shelf.id, badge: true };
      group.add(badge);
      badges.push(badge);

      row.cases.forEach(function (cs) {
        const key = row.shelf.id + ":" + cs.caseNum;
        const cx = (cs.xLeft + cs.xRight) / 2;
        const label = caseCode(row.shelf.label, cs.caseNum);

        // Code sticker on the front edge of the board under the cubby.
        const plateW = Math.min(5.5, cs.w * 0.5);
        const plate = new THREE.Mesh(
          new THREE.PlaneGeometry(plateW, 1.35),
          new THREE.MeshStandardMaterial({
            map: cachedTexture("lbl:" + label, function () {
              return makeLabelCanvas(label);
            }),
            roughness: 0.8,
          })
        );
        plate.material.userData.owned = true;
        plate.position.set(cx, yb - BOARD / 2, DEPTH / 2 + 0.03);
        group.add(plate);

        // Invisible pick volume.
        const hit = new THREE.Mesh(new THREE.BoxGeometry(cs.w, rh, DEPTH), hitMat);
        hit.position.set(cx, yb + rh / 2, 0);
        hit.userData = { shelfId: row.shelf.id, caseNum: cs.caseNum, label: row.shelf.label, key: key, row: row, cs: cs };
        group.add(hit);
        hitBoxes.push(hit);
        caseIndex.set(key, { row: row, cs: cs, hit: hit, cx: cx });

        // Books.
        const items = (byCase.get(key) || []).slice().sort(function (a, b) {
          return a.position - b.position;
        });
        if (!items.length) return;
        const usable = cs.w - 0.8;
        let total = 0;
        const dims = items.map(function (p) {
          const base = BOOK_DIMS[p.media_kind] || BOOK_DIMS.manga;
          const sk = hashStr(seriesKey(p.title));
          const h = Math.min(rh - 1.2, base.h + ((sk % 7) - 3) * 0.35);
          const t = base.t * (0.92 + ((hashStr(p.title + "#" + p.volume) % 9) / 50));
          total += t;
          return { h: h, d: base.d, t: t };
        });
        const squeeze = total > usable ? usable / total : 1;
        let x = cs.xLeft + 0.4;
        items.forEach(function (p, i) {
          const dm = dims[i];
          const t = Math.max(0.35, dm.t * squeeze - 0.03);
          const color = colorFor(p.title);
          const spineTex = cachedTexture(
            "sp:" + seriesKey(p.title) + "|" + color + "|" + p.volume + "|" + p.media_kind + "|" + Math.round(t * 10),
            function () {
              return makeSpineCanvas(p.title, p.volume, color, t, dm.h);
            }
          );
          const spineMat = new THREE.MeshStandardMaterial({ map: spineTex, roughness: 0.5 });
          spineMat.userData.owned = true;
          const cover = coverMaterial(color);
          const mesh = new THREE.Mesh(new THREE.BoxGeometry(t, dm.h, dm.d), [
            cover, cover, pagesMat, pagesMat, spineMat, pagesMat,
          ]);
          const jitter = ((hashStr(p.id + ":z") % 7) - 3) * 0.12;
          mesh.position.set(x + t / 2, yb + dm.h / 2, DEPTH / 2 - 1.2 - dm.d / 2 + jitter);
          mesh.castShadow = true;
          mesh.receiveShadow = true;
          mesh.userData = { placement: p, key: key };
          group.add(mesh);
          books.push(mesh);
          x += t + 0.03;
        });
      });
    });

    return group;
  }

  function fxFor(key, lineMat, withFill) {
    const info = caseIndex.get(key);
    if (!info) return null;
    const g = new THREE.Group();
    const geo = new THREE.BoxGeometry(Math.max(0.2, info.cs.w - 0.2), Math.max(0.2, info.row.h - 0.2), DEPTH - BACK - 0.4);
    const lines = new THREE.LineSegments(new THREE.EdgesGeometry(geo), lineMat);
    g.add(lines);
    if (withFill) {
      const fillMesh = new THREE.Mesh(geo, hiFillMat);
      g.add(fillMesh);
    } else {
      geo.dispose();
    }
    g.position.set(info.cx, info.row.yBottom + info.row.h / 2, BACK / 2 + 0.1);
    return g;
  }

  function clearFx(fx) {
    if (!fx) return null;
    if (fx.parent) fx.parent.remove(fx);
    fx.traverse(function (o) {
      if (o.geometry) o.geometry.dispose();
    });
    return null;
  }

  function refreshFx() {
    selectedFx = clearFx(selectedFx);
    hoverFx = clearFx(hoverFx);
    if (!furniture) return;
    if (active) {
      selectedFx = fxFor(active.shelfId + ":" + active.caseNum, hiLineMat, true);
      if (selectedFx) furniture.add(selectedFx);
    }
    const activeKey = active ? active.shelfId + ":" + active.caseNum : null;
    if (hoverKey && hoverKey !== activeKey) {
      hoverFx = fxFor(hoverKey, hoverLineMat, false);
      if (hoverFx) furniture.add(hoverFx);
    }
    needsRender = true;
  }

  function frameScene(keepView) {
    if (!layout) return;
    const W = layout.W + 14;
    const H = layout.H;
    const rect = container.getBoundingClientRect();
    const aspect = Math.max(0.3, rect.width / Math.max(1, rect.height));
    const vfov = (camera.fov * Math.PI) / 180;
    const distH = H / 2 / Math.tan(vfov / 2);
    const distW = W / 2 / (Math.tan(vfov / 2) * aspect);
    fitDistance = Math.max(distH, distW) * 1.1 + DEPTH / 2;

    const cx0 = layout.cx;
    const target = new THREE.Vector3(cx0, H / 2, 0);
    controls.minDistance = Math.max(30, fitDistance * 0.22);
    controls.maxDistance = fitDistance * 2.2;

    // Ground and light follow the furniture size.
    const R = Math.max(W, H) * 1.4;
    ground.scale.set(R, R, 1);
    ground.position.x = cx0;
    key.position.set(cx0 - W * 0.6, H * 1.25, DEPTH + Math.max(W, H) * 0.9);
    key.target.position.set(cx0, H * 0.4, 0);
    const sc = key.shadow.camera;
    const half = Math.max(W, H) * 0.75;
    sc.left = -half;
    sc.right = half;
    sc.top = half;
    sc.bottom = -half;
    sc.near = 1;
    sc.far = Math.max(W, H) * 4 + DEPTH * 4;
    sc.updateProjectionMatrix();
    fill.position.set(cx0 + W, H * 0.6, DEPTH * 3);

    if (keepView) return;
    const saved = opts.loadView ? opts.loadView() : null;
    if (arrange) {
      // Straight front view: what you drag lines up with the real piece of furniture.
      camera.position.set(target.x, target.y, target.z + fitDistance);
      controls.target.copy(target);
    } else if (saved && saved.p && saved.t) {
      camera.position.set(saved.p[0], saved.p[1], saved.p[2]);
      controls.target.set(saved.t[0], saved.t[1], saved.t[2]);
    } else {
      const az = -0.32;
      const el = 0.1;
      camera.position.set(
        target.x + Math.sin(az) * Math.cos(el) * fitDistance,
        target.y + Math.sin(el) * fitDistance,
        target.z + Math.cos(az) * Math.cos(el) * fitDistance
      );
      controls.target.copy(target);
    }
    controls.update();
    needsRender = true;
  }

  function clampTarget() {
    if (!layout) return;
    const t = controls.target;
    const mx = layout.W / 2;
    const before = t.clone();
    t.x = Math.max(layout.cx - mx, Math.min(layout.cx + mx, t.x));
    t.y = Math.max(0, Math.min(layout.H, t.y));
    t.z = Math.max(-DEPTH / 2, Math.min(DEPTH, t.z));
    if (!before.equals(t)) camera.position.add(t.clone().sub(before));
  }

  function resize() {
    const rect = container.getBoundingClientRect();
    const w = Math.max(1, Math.round(rect.width));
    const h = Math.max(1, Math.round(rect.height));
    renderer.setSize(w, h, false);
    renderer.domElement.style.width = w + "px";
    renderer.domElement.style.height = h + "px";
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    if (layout) frameScene(true);
    needsRender = true;
  }

  const ro = new ResizeObserver(resize);
  ro.observe(container);

  let saveTimer = null;
  controls.addEventListener("change", function () {
    clampTarget();
    needsRender = true;
    if (opts.saveView) {
      clearTimeout(saveTimer);
      saveTimer = setTimeout(function () {
        opts.saveView({
          p: camera.position.toArray().map(function (v) { return Math.round(v * 10) / 10; }),
          t: controls.target.toArray().map(function (v) { return Math.round(v * 10) / 10; }),
        });
      }, 400);
    }
  });

  function loop() {
    if (disposed) return;
    requestAnimationFrame(loop);
    controls.update();
    if (rebuildPending) {
      rebuildPending = false;
      update(lastShelves, lastPlacements, active);
    }
    if (needsRender) {
      needsRender = false;
      renderer.render(scene, camera);
    }
  }
  requestAnimationFrame(loop);

  /* ---------- picking ---------- */

  const raycaster = new THREE.Raycaster();
  const ndc = new THREE.Vector2();
  function setNdc(ev) {
    const r = renderer.domElement.getBoundingClientRect();
    ndc.x = ((ev.clientX - r.left) / r.width) * 2 - 1;
    ndc.y = -((ev.clientY - r.top) / r.height) * 2 + 1;
    raycaster.setFromCamera(ndc, camera);
  }
  function pickBook() {
    const hits = raycaster.intersectObjects(books, false);
    return hits.length ? hits[0].object : null;
  }
  function pickCase() {
    const b = pickBook();
    if (b) return caseIndex.get(b.userData.key).hit;
    const hits = raycaster.intersectObjects(hitBoxes, false);
    return hits.length ? hits[0].object : null;
  }

  let down = null;
  if (interactive) {
    renderer.domElement.addEventListener("pointerdown", function (ev) {
      down = { x: ev.clientX, y: ev.clientY, t: performance.now(), button: ev.button };
    });
    renderer.domElement.addEventListener("pointerup", function (ev) {
      if (!down) return;
      const moved = Math.hypot(ev.clientX - down.x, ev.clientY - down.y);
      const quick = performance.now() - down.t < 600;
      const btn = down.button;
      down = null;
      if (btn !== 0 || moved > 6 || !quick) return;
      setNdc(ev);
      const hit = pickCase();
      if (hit && opts.onPick) {
        opts.onPick(hit.userData.shelfId, hit.userData.caseNum, hit.userData.label);
      }
    });
    renderer.domElement.addEventListener("pointermove", function (ev) {
      if (ev.pointerType !== "mouse" || ev.buttons) {
        tooltip.hidden = true;
        return;
      }
      setNdc(ev);
      const book = pickBook();
      const hit = book ? caseIndex.get(book.userData.key).hit : pickCase();
      const k = hit ? hit.userData.key : null;
      renderer.domElement.style.cursor = hit ? "pointer" : "grab";
      if (k !== hoverKey) {
        hoverKey = k;
        refreshFx();
      }
      if (book) {
        const p = book.userData.placement;
        tooltip.textContent = p.title + (p.volume ? " · T" + p.volume : "") + "  —  " + (p.code || "");
        const r = container.getBoundingClientRect();
        tooltip.style.left = ev.clientX - r.left + 14 + "px";
        tooltip.style.top = ev.clientY - r.top + 14 + "px";
        tooltip.hidden = false;
      } else {
        tooltip.hidden = true;
      }
    });
    renderer.domElement.addEventListener("pointerleave", function () {
      tooltip.hidden = true;
      if (hoverKey) {
        hoverKey = null;
        refreshFx();
      }
    });
  }


  /* ---------- arrange mode (editor) ---------- */

  const frontPlane = new THREE.Plane(new THREE.Vector3(0, 0, 1), -DEPTH / 2);
  const planePoint = new THREE.Vector3();
  const SNAP = 0.5;
  let drag = null;
  let selection = null; // { shelfId, caseIdx } (caseIdx null = whole shelf)

  function snap(v) {
    return Math.round(v / SNAP) * SNAP;
  }

  function pointOnFront(ev) {
    setNdc(ev);
    return raycaster.ray.intersectPlane(frontPlane, planePoint) ? planePoint.clone() : null;
  }

  function rowFor(shelfId) {
    if (!layout) return null;
    return layout.rows.find(function (r) { return r.shelf.id === shelfId; }) || null;
  }

  // Freeze every row where it is drawn now, so moving one row never shifts the others.
  function materializeAll() {
    if (!layout) return;
    layout.rows.forEach(function (r) {
      if (!r.custom || !validLayout(r.shelf) || r.shelf.layout.cases.length !== r.cases.length) {
        r.shelf.layout = layoutSnapshot(r);
      }
    });
  }

  function layoutsPayload() {
    const out = {};
    lastShelves.forEach(function (s) {
      out[s.id] = s.layout || null;
    });
    return out;
  }

  function notifyLayout() {
    if (opts.onLayoutChange) opts.onLayoutChange(layoutsPayload());
  }

  // What a press at this point would grab: resize handles win over moving.
  function grabAt(ev) {
    setNdc(ev);
    const pt = pointOnFront(ev);
    if (!pt) return null;
    const b = raycaster.intersectObjects(badges, false);
    if (b.length) return { mode: "shelf", shelfId: b[0].object.userData.shelfId, caseIdx: null, pt: pt };
    const hits = raycaster.intersectObjects(hitBoxes, false);
    if (!hits.length) return null;
    const u = hits[0].object.userData;
    const row = u.row;
    const cs = u.cs;
    const caseIdx = row.cases.indexOf(cs);
    const tol = Math.max(0.8, Math.min(fitDistance * 0.012, cs.w * 0.25, row.h * 0.25));
    if (pt.y > row.yBottom + row.h - tol) return { mode: "height", shelfId: row.shelf.id, caseIdx: null, pt: pt };
    if (arrangeTarget === "shelf") return { mode: "shelf", shelfId: row.shelf.id, caseIdx: null, pt: pt };
    if (pt.x < cs.xLeft + tol) return { mode: "left", shelfId: row.shelf.id, caseIdx: caseIdx, pt: pt };
    if (pt.x > cs.xRight - tol) return { mode: "right", shelfId: row.shelf.id, caseIdx: caseIdx, pt: pt };
    return { mode: "case", shelfId: row.shelf.id, caseIdx: caseIdx, pt: pt };
  }

  const CURSORS = { shelf: "move", case: "move", left: "ew-resize", right: "ew-resize", height: "ns-resize" };

  function applyDrag(dx, dy) {
    const row = rowFor(drag.shelfId);
    if (!row) return;
    const o = drag.orig;
    const l = JSON.parse(JSON.stringify(o));
    const minY = PLINTH + BOARD;
    if (drag.mode === "shelf") {
      l.y = Math.max(minY, snap(o.y + dy));
      l.cases.forEach(function (c, i) { c.x = round1(snap(o.cases[i].x + dx)); });
    } else if (drag.mode === "height") {
      l.h = Math.max(8, snap(o.h + dy));
    } else {
      const c = l.cases[drag.caseIdx];
      const oc = o.cases[drag.caseIdx];
      if (drag.mode === "case") {
        c.x = snap(oc.x + dx);
      } else if (drag.mode === "left") {
        const nx = Math.min(snap(oc.x + dx), oc.x + oc.w - 4);
        c.w = oc.w + (oc.x - nx);
        c.x = nx;
      } else if (drag.mode === "right") {
        c.w = Math.max(4, snap(oc.w + dx));
      }
      c.x = round1(c.x);
      c.w = round1(c.w);
    }
    l.y = round1(l.y);
    l.h = round1(l.h);
    row.shelf.layout = l;
    rebuildPending = true;
  }

  let nudgeTimer = null;
  // Arrow keys: 1 cm (0.1 cm with Shift), saved shortly after the last press.
  function nudge(dx, dy) {
    if (!selection) return;
    const row = rowFor(selection.shelfId);
    if (!row) return;
    materializeAll();
    const l = JSON.parse(JSON.stringify(row.shelf.layout));
    if (selection.caseIdx == null) {
      l.y = Math.max(PLINTH + BOARD, round1(l.y + dy));
      l.cases.forEach(function (c) { c.x = round1(c.x + dx); });
    } else if (l.cases[selection.caseIdx]) {
      l.cases[selection.caseIdx].x = round1(l.cases[selection.caseIdx].x + dx);
    }
    row.shelf.layout = l;
    rebuildPending = true;
    clearTimeout(nudgeTimer);
    nudgeTimer = setTimeout(notifyLayout, 400);
  }

  function selectionFx() {
    if (!selection) return null;
    const row = rowFor(selection.shelfId);
    if (!row) return null;
    if (selection.caseIdx != null) {
      const cs = row.cases[selection.caseIdx];
      return cs ? { shelfId: row.shelf.id, caseNum: cs.caseNum } : null;
    }
    return null;
  }

  if (opts.editable) {
    const el = renderer.domElement;
    el.addEventListener("pointerdown", function (ev) {
      if (!arrange || ev.button !== 0) return;
      const g = grabAt(ev);
      if (!g) {
        selection = null;
        setActive(null);
        if (opts.onSelect) opts.onSelect(null);
        return;
      }
      ev.preventDefault();
      ev.stopImmediatePropagation();
      materializeAll();
      const row = rowFor(g.shelfId);
      drag = {
        mode: g.mode,
        shelfId: g.shelfId,
        caseIdx: g.caseIdx,
        start: g.pt,
        moved: false,
        orig: JSON.parse(JSON.stringify(row.shelf.layout)),
      };
      controls.enabled = false;
      el.setPointerCapture(ev.pointerId);
      selection = { shelfId: g.shelfId, caseIdx: g.mode === "shelf" || g.mode === "height" ? null : g.caseIdx };
      const fx = selectionFx();
      setActive(fx);
      if (opts.onSelect) opts.onSelect({ shelfId: g.shelfId, caseNum: fx ? fx.caseNum : null, label: row.shelf.label });
    }, { capture: true });

    el.addEventListener("pointermove", function (ev) {
      if (!arrange) return;
      if (!drag) {
        if (ev.buttons) return;
        const g = grabAt(ev);
        el.style.cursor = g ? CURSORS[g.mode] : "grab";
        return;
      }
      const pt = pointOnFront(ev);
      if (!pt) return;
      const dx = pt.x - drag.start.x;
      const dy = pt.y - drag.start.y;
      if (!drag.moved && Math.abs(dx) < 0.3 && Math.abs(dy) < 0.3) return;
      drag.moved = true;
      applyDrag(dx, dy);
    });

    function endDrag(ev) {
      if (!drag) return;
      const moved = drag.moved;
      drag = null;
      controls.enabled = true;
      if (el.hasPointerCapture && el.hasPointerCapture(ev.pointerId)) el.releasePointerCapture(ev.pointerId);
      if (moved) notifyLayout();
    }
    el.addEventListener("pointerup", endDrag);
    el.addEventListener("pointercancel", endDrag);

    window.addEventListener("keydown", function (ev) {
      if (!arrange || !selection) return;
      const tag = (document.activeElement && document.activeElement.tagName) || "";
      if (/^(INPUT|TEXTAREA|SELECT)$/.test(tag)) return;
      const step = ev.shiftKey ? 0.1 : 1;
      let dx = 0;
      let dy = 0;
      if (ev.key === "ArrowLeft") dx = -step;
      else if (ev.key === "ArrowRight") dx = step;
      else if (ev.key === "ArrowUp") dy = step;
      else if (ev.key === "ArrowDown") dy = -step;
      else return;
      if (selection.caseIdx != null && dy) return;
      ev.preventDefault();
      nudge(dx, dy);
    });
  }

  function setArrange(on) {
    arrange = !!on;
    controls.enableRotate = !arrange;
    drag = null;
    controls.enabled = true;
    if (!arrange) {
      selection = null;
      setActive(null);
      renderer.domElement.style.cursor = "";
    }
    frameScene(false);
  }

  function setArrangeTarget(t) {
    arrangeTarget = t === "shelf" ? "shelf" : "case";
    if (selection) {
      selection = arrangeTarget === "shelf" ? { shelfId: selection.shelfId, caseIdx: null } : selection;
      setActive(selectionFx());
    }
  }

  /* ---------- public API ---------- */

  function update(shelves, placements, activeCase) {
    lastShelves = shelves || [];
    lastPlacements = placements || [];
    usedKeys = new Set();
    if (furniture) {
      scene.remove(furniture);
      disposeGroup(furniture);
      selectedFx = null;
      hoverFx = null;
    }
    const prevSize = layout ? layout.W + "x" + layout.H : null;
    furniture = buildFurniture(shelves || [], placements || []);
    scene.add(furniture);
    // Drop textures no longer used.
    textureCache.forEach(function (tex, k) {
      if (!usedKeys.has(k)) {
        tex.dispose();
        textureCache.delete(k);
      }
    });
    active = activeCase || null;
    const sizeChanged = prevSize !== layout.W + "x" + layout.H;
    // First build, or the structure changed (editor): frame the whole piece again.
    frameScene(!(firstFit || (sizeChanged && !arrange)));
    firstFit = false;
    refreshFx();
  }

  function setActive(activeCase) {
    active = activeCase || null;
    refreshFx();
  }

  function dolly(factor) {
    const dir = camera.position.clone().sub(controls.target);
    let len = dir.length() * factor;
    len = Math.max(controls.minDistance, Math.min(controls.maxDistance, len));
    dir.setLength(len);
    camera.position.copy(controls.target).add(dir);
    controls.update();
    needsRender = true;
  }

  function resetView() {
    if (opts.saveView) opts.saveView(null);
    const loader = opts.loadView;
    opts.loadView = null;
    frameScene(false);
    opts.loadView = loader;
  }

  function dispose() {
    disposed = true;
    ro.disconnect();
    controls.dispose();
    if (furniture) disposeGroup(furniture);
    textureCache.forEach(function (t) { t.dispose(); });
    renderer.dispose();
  }

  resize();

  return {
    update: update,
    setActive: setActive,
    setArrange: setArrange,
    setArrangeTarget: setArrangeTarget,
    cancelPendingSave: function () { clearTimeout(nudgeTimer); },
    colorFor: colorFor,
    zoomIn: function () { dolly(0.82); },
    zoomOut: function () { dolly(1.22); },
    resetView: resetView,
    dispose: dispose,
  };
}
