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

function computeLayout(shelves) {
  const rows = shelves.slice().sort(shelfOrder);
  let innerW = 0;
  rows.forEach(function (s) {
    const cc = Math.max(1, s.case_count | 0);
    const need = Math.max(CUBBY_MIN_W, clampBooks(s.books_per_case) * 1.75 + 2);
    innerW = Math.max(innerW, cc * need + (cc - 1) * BOARD);
  });
  if (!innerW) innerW = 4 * CUBBY_MIN_W;
  const W = innerW + 2 * BOARD;
  const H = PLINTH + rows.length * ROW_H + (rows.length + 1) * BOARD;
  const out = [];
  rows.forEach(function (s, i) {
    const cc = Math.max(1, s.case_count | 0);
    const cubbyW = (innerW - (cc - 1) * BOARD) / cc;
    // Row 0 is the top row.
    const yBottom = H - BOARD - (i + 1) * ROW_H - i * BOARD;
    const cases = [];
    for (let c = 1; c <= cc; c++) {
      const xLeft = -innerW / 2 + (c - 1) * (cubbyW + BOARD);
      cases.push({ caseNum: c, xLeft: xLeft, xRight: xLeft + cubbyW, w: cubbyW });
    }
    out.push({ shelf: s, yBottom: yBottom, cubbyW: cubbyW, cases: cases });
  });
  return { W: W, H: H, innerW: innerW, rows: out };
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
    const group = new THREE.Group();

    // Carcass.
    addBoard(group, BOARD, H, DEPTH, -W / 2 + BOARD / 2, H / 2, 0, true);
    addBoard(group, BOARD, H, DEPTH, W / 2 - BOARD / 2, H / 2, 0, true);
    addBoard(group, W, BOARD, DEPTH, 0, H - BOARD / 2, 0, false);
    const plinth = addBoard(group, innerW, PLINTH, DEPTH - 3, 0, PLINTH / 2, -1.5, false);
    plinth.material = backMat;
    const back = new THREE.Mesh(new THREE.BoxGeometry(innerW, H - BOARD - PLINTH, BACK), backMat);
    back.position.set(0, PLINTH + (H - BOARD - PLINTH) / 2, -DEPTH / 2 + BACK / 2);
    back.receiveShadow = true;
    group.add(back);

    hitBoxes = [];
    books = [];
    caseIndex = new Map();

    const byCase = new Map();
    (placements || []).forEach(function (p) {
      const k = p.shelf_id + ":" + p.case_num;
      if (!byCase.has(k)) byCase.set(k, []);
      byCase.get(k).push(p);
    });

    layout.rows.forEach(function (row, ri) {
      const yb = row.yBottom;
      // Bottom board of this row (the top board of the carcass closes row 0).
      addBoard(group, innerW, BOARD, DEPTH, 0, yb - BOARD / 2, 0, false);
      // Vertical dividers.
      for (let c = 1; c < row.cases.length; c++) {
        const x = row.cases[c - 1].xRight + BOARD / 2;
        addBoard(group, BOARD, ROW_H, DEPTH - BACK, x, yb + ROW_H / 2, BACK / 2, true);
      }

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
      badge.position.set(-W / 2 - 5, yb + ROW_H / 2, DEPTH / 2 - 4);
      group.add(badge);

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
        const hit = new THREE.Mesh(new THREE.BoxGeometry(cs.w, ROW_H, DEPTH), hitMat);
        hit.position.set(cx, yb + ROW_H / 2, 0);
        hit.userData = { shelfId: row.shelf.id, caseNum: cs.caseNum, label: row.shelf.label, key: key };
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
          const h = Math.min(ROW_H - 1.2, base.h + ((sk % 7) - 3) * 0.35);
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
    const geo = new THREE.BoxGeometry(info.cs.w - 0.2, ROW_H - 0.2, DEPTH - BACK - 0.4);
    const lines = new THREE.LineSegments(new THREE.EdgesGeometry(geo), lineMat);
    g.add(lines);
    if (withFill) {
      const fillMesh = new THREE.Mesh(geo, hiFillMat);
      g.add(fillMesh);
    } else {
      geo.dispose();
    }
    g.position.set(info.cx, info.row.yBottom + ROW_H / 2, BACK / 2 + 0.1);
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
    fitDistance = Math.max(distH, distW) * 1.04 + DEPTH / 2;

    const target = new THREE.Vector3(0, H / 2, 0);
    controls.minDistance = Math.max(30, fitDistance * 0.22);
    controls.maxDistance = fitDistance * 2.2;

    // Ground and light follow the furniture size.
    const R = Math.max(W, H) * 1.4;
    ground.scale.set(R, R, 1);
    key.position.set(-W * 0.6, H * 1.25, DEPTH + Math.max(W, H) * 0.9);
    key.target.position.set(0, H * 0.4, 0);
    const sc = key.shadow.camera;
    const half = Math.max(W, H) * 0.75;
    sc.left = -half;
    sc.right = half;
    sc.top = half;
    sc.bottom = -half;
    sc.near = 1;
    sc.far = Math.max(W, H) * 4 + DEPTH * 4;
    sc.updateProjectionMatrix();
    fill.position.set(W, H * 0.6, DEPTH * 3);

    if (keepView) return;
    const saved = opts.loadView ? opts.loadView() : null;
    if (saved && saved.p && saved.t) {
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
    t.x = Math.max(-mx, Math.min(mx, t.x));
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

  /* ---------- public API ---------- */

  function update(shelves, placements, activeCase) {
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
    frameScene(!(firstFit || sizeChanged));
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
    colorFor: colorFor,
    zoomIn: function () { dolly(0.82); },
    zoomOut: function () { dolly(1.22); },
    resetView: resetView,
    dispose: dispose,
  };
}
