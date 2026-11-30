// Génère les poses du hibou BookStorage en SVG autonomes (viewBox 220x220).
// Usage : node scripts/generate_owl_mascot.js static/brand/mascots/hibou
const fs = require("fs");
const K = { ink:"#1e1b4b", ind:"#4f46e5", indL:"#6366f1", indLL:"#818cf8", indD:"#3730a3", indDD:"#312e81",
  peri:"#c7d2fe", periD:"#a5b4fc", pale:"#eef2ff", or:"#f97316", orD:"#ea580c", orL:"#fdba74", cream:"#fff7ed",
  page:"#fef3c7", w:"#ffffff", drop:"#7dd3fc", blush:"#fb7185", steel:"#94a3b8", steelL:"#cbd5e1" };
const S = `stroke="${K.ink}" stroke-width="4" stroke-linejoin="round" stroke-linecap="round"`;
const St = `stroke="${K.ink}" stroke-width="3" stroke-linejoin="round" stroke-linecap="round"`;

const defs = `<defs>
 <radialGradient id="gBody" cx="40%" cy="30%" r="75%"><stop offset="0" stop-color="${K.indL}"/><stop offset=".6" stop-color="${K.ind}"/><stop offset="1" stop-color="${K.indD}"/></radialGradient>
 <radialGradient id="gBelly" cx="50%" cy="35%" r="70%"><stop offset="0" stop-color="${K.pale}"/><stop offset="1" stop-color="${K.peri}"/></radialGradient>
 <linearGradient id="gWing" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="${K.indD}"/><stop offset="1" stop-color="${K.indDD}"/></linearGradient>
 <linearGradient id="gOr" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="${K.orL}"/><stop offset="1" stop-color="${K.or}"/></linearGradient>
</defs>`;

// Yeux : open | up | side | closed | happy | swirl
function eye(cx, cy, st) {
  if (st === "closed") return `<path d="M${cx-10} ${cy+1} q10 8 20 0" fill="none" ${S}/>`;
  if (st === "happy") return `<path d="M${cx-10} ${cy+5} q10 -12 20 0" fill="none" ${S}/>`;
  if (st === "swirl") return `<path d="M${cx} ${cy} m-1 0 a2 2 0 1 1 3 1 a4.5 4.5 0 1 1 -7 -3 a7 7 0 1 1 11 8" fill="none" stroke="${K.ink}" stroke-width="2.6" stroke-linecap="round"/>`;
  const dx = st === "side" ? 3 : 0, dy = st === "up" ? -4 : 0;
  return `<circle cx="${cx+dx}" cy="${cy+dy}" r="10" fill="${K.ink}"/>
   <circle cx="${cx+dx}" cy="${cy+dy+2}" r="6.5" fill="${K.indDD}"/>
   <circle cx="${cx+dx-3.5}" cy="${cy+dy-3.5}" r="3.6" fill="${K.w}"/><circle cx="${cx+dx+4}" cy="${cy+dy+4}" r="1.6" fill="${K.w}"/>`;
}

const Q = (x, y, s = 1) => `<g transform="translate(${x} ${y}) scale(${s})"><path d="M-8 -10 q0 -12 10 -12 q11 0 11 10 q0 7 -8 11 q-3 2 -3 7" fill="none" stroke="${K.ink}" stroke-width="9" stroke-linecap="round"/><path d="M-8 -10 q0 -12 10 -12 q11 0 11 10 q0 7 -8 11 q-3 2 -3 7" fill="none" stroke="${K.or}" stroke-width="4.5" stroke-linecap="round"/><circle cx="2" cy="17" r="5" fill="${K.or}" stroke="${K.ink}" stroke-width="2.5"/></g>`;
const Z = (x, y, s) => `<path transform="translate(${x} ${y}) scale(${s})" d="M0 0 h12 l-12 14 h12" fill="none" stroke="${K.indLL}" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round"/>`;
const zzz = (x, y) => Z(x, y, 1.2) + Z(x + 18, y - 18, .9) + Z(x + 31, y - 32, .65);
const sparkle = (x, y, s = 1) => `<path transform="translate(${x} ${y}) scale(${s})" d="M0 -11 Q2 -2 11 0 Q2 2 0 11 Q-2 2 -11 0 Q-2 -2 0 -11 Z" fill="${K.orL}" stroke="${K.or}" stroke-width="1.6"/>`;
const drop = (x, y) => `<path d="M${x} ${y} q-9 13 0 18 q9 -5 0 -18 z" fill="${K.drop}" stroke="${K.ink}" stroke-width="2.5"/><path d="M${x-2} ${y+8} q-1 3 1 5" stroke="${K.w}" stroke-width="2" fill="none" stroke-linecap="round"/>`;

function book(cx, cy, w = 58) {
  const h = w * .42;
  return `<g ${St}><path d="M${cx} ${cy+4} L${cx-w/2-5} ${cy+2} L${cx-w/2-5} ${cy-h+2} L${cx} ${cy-h*.7} L${cx+w/2+5} ${cy-h+2} L${cx+w/2+5} ${cy+2} Z" fill="url(#gOr)"/>
   <path d="M${cx} ${cy} Q${cx-w*.25} ${cy-h*.3} ${cx-w/2} ${cy-h*.1} L${cx-w/2} ${cy-h} Q${cx-w*.25} ${cy-h*1.2} ${cx} ${cy-h*.85} Z" fill="${K.cream}"/>
   <path d="M${cx} ${cy} Q${cx+w*.25} ${cy-h*.3} ${cx+w/2} ${cy-h*.1} L${cx+w/2} ${cy-h} Q${cx+w*.25} ${cy-h*1.2} ${cx} ${cy-h*.85} Z" fill="${K.cream}"/></g>
   <path d="M${cx-w*.38} ${cy-h*.7} q${w*.14} -4 ${w*.28} 0 M${cx-w*.38} ${cy-h*.5} q${w*.14} -4 ${w*.28} 0 M${cx+w*.1} ${cy-h*.7} q${w*.14} -4 ${w*.28} 0 M${cx+w*.1} ${cy-h*.5} q${w*.14} -4 ${w*.28} 0" fill="none" stroke="${K.periD}" stroke-width="2" stroke-linecap="round"/>
   <path d="M${cx+w*.3} ${cy-h*.95} v${h*.9} l4 -4 l4 4 v${-h*.95}" fill="${K.ind}" stroke="${K.ink}" stroke-width="2"/>`;
}
function bookStack(cx, y) {
  const b = (yy, w, c, off) => `<rect x="${cx-w/2+off}" y="${yy}" width="${w}" height="16" rx="3" fill="${c}" ${St}/><path d="M${cx-w/2+off+8} ${yy} v16" stroke="${K.ink}" stroke-width="2"/><path d="M${cx+w/2+off-3} ${yy+3} v10" stroke="${K.cream}" stroke-width="3" stroke-linecap="round"/>`;
  return b(y, 120, K.or, -4) + b(y - 16, 108, K.indLL, 6) ;
}
const wrench = (x, y, r = -35) => `<g transform="translate(${x} ${y}) rotate(${r})"><rect x="-4.5" y="-2" width="9" height="40" rx="4" fill="${K.steel}" ${St}/><path d="M-12 -16 a12 12 0 1 0 24 0 l-6 0 l0 7 l-12 0 l0 -7 z" fill="${K.steelL}" ${St}/></g>`;
const padlock = (x, y) => `<g transform="translate(${x} ${y})"><path d="M-11 0 v-10 a11 11 0 0 1 22 0 v10" fill="none" stroke="${K.ink}" stroke-width="9"/><path d="M-11 0 v-10 a11 11 0 0 1 22 0 v10" fill="none" stroke="${K.steelL}" stroke-width="4"/><rect x="-17" y="-2" width="34" height="28" rx="6" fill="url(#gOr)" ${St}/><circle cx="0" cy="9" r="4" fill="${K.ink}"/><path d="M0 11 v7" stroke="${K.ink}" stroke-width="3.5" stroke-linecap="round"/></g>`;
const helmet = `<path d="M62 62 C62 30 158 30 158 62 Z" fill="url(#gOr)" ${S}/><path d="M52 64 H168" ${S}/><path d="M52 64 H168" stroke="${K.or}" stroke-width="5" stroke-linecap="round"/><path d="M110 32 v28 M92 36 l3 24 M128 36 l-3 24" stroke="${K.orD}" stroke-width="3" stroke-linecap="round"/>`;

// Ailes
const W = {
  restL: `<path d="M50 120 C34 140 36 170 54 186 C62 168 66 146 64 124 Z" fill="url(#gWing)" ${S}/><path d="M48 150 q6 4 10 0 M50 166 q5 3 8 0" fill="none" stroke="${K.indLL}" stroke-width="2.5" stroke-linecap="round"/>`,
  restR: `<path d="M170 120 C186 140 184 170 166 186 C158 168 154 146 156 124 Z" fill="url(#gWing)" ${S}/><path d="M172 150 q-6 4 -10 0 M170 166 q-5 3 -8 0" fill="none" stroke="${K.indLL}" stroke-width="2.5" stroke-linecap="round"/>`,
  waveL: `<path d="M52 122 C30 112 18 88 22 62 C38 72 54 96 62 116 Z" fill="url(#gWing)" ${S}/><path d="M30 80 q4 6 10 6 M36 96 q4 4 10 4" fill="none" stroke="${K.indLL}" stroke-width="2.5" stroke-linecap="round"/>`,
  upR: `<path d="M166 120 C190 112 204 92 202 66 C184 74 166 96 158 116 Z" fill="url(#gWing)" ${S}/><path d="M192 84 q-4 6 -10 6 M184 98 q-4 4 -10 4" fill="none" stroke="${K.indLL}" stroke-width="2.5" stroke-linecap="round"/>`,
  holdL: `<path d="M52 124 C40 144 52 164 76 170 C76 156 70 138 62 124 Z" fill="url(#gWing)" ${S}/>`,
  holdR: `<path d="M168 124 C180 144 168 164 144 170 C144 156 150 138 158 124 Z" fill="url(#gWing)" ${S}/>`,
  headR: `<path d="M164 122 C188 108 192 80 176 60 C164 76 156 98 156 118 Z" fill="url(#gWing)" ${S}/>`,
};

function owl({ eyes = "open", wingL = W.restL, wingR = W.restR, front = "", back = "", top = "", fx = "", beak = "normal", tilt = 0, feetY = 0, blush = true }) {
  const lens = (cx) => `<circle cx="${cx}" cy="92" r="21" fill="${K.w}" fill-opacity=".18" ${S}/><path d="M${cx-12} ${82} a14 14 0 0 1 9 -6" stroke="${K.w}" stroke-width="3" fill="none" stroke-linecap="round" opacity=".9"/>`;
  const beakSvg = beak === "open"
    ? `<path d="M100 108 L120 108 L110 118 Z" fill="url(#gOr)" ${St}/><path d="M102 118 Q110 128 118 118 Z" fill="${K.orD}" ${St}/>`
    : `<path d="M99 108 L121 108 L110 124 Z" fill="url(#gOr)" ${St}/>`;
  const scallops = [[92,140],[110,138],[128,140],[84,156],[101,154],[119,154],[137,156],[92,170],[110,169],[128,170]]
    .map(([x, y]) => `<path d="M${x-7} ${y} q7 7 14 0" fill="none" stroke="${K.periD}" stroke-width="2.6" stroke-linecap="round"/>`).join("");
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 220 220" role="img">${defs}
  <ellipse cx="110" cy="208" rx="58" ry="7" fill="${K.ink}" opacity=".13"/>
  ${back}
  <g transform="rotate(${tilt} 110 200)">
  <path d="M66 66 L56 26 L94 50 Z M154 66 L164 26 L126 50 Z" fill="url(#gBody)" ${S}/>
  <path d="M64 40 L72 56 M156 40 L148 56" stroke="${K.indLL}" stroke-width="2.5" stroke-linecap="round"/>
  <path d="M110 44 C158 44 176 86 176 128 C176 172 148 196 110 196 C72 196 44 172 44 128 C44 86 62 44 110 44 Z" fill="url(#gBody)" ${S}/>
  <path d="M74 62 q36 -16 72 0" fill="none" stroke="${K.indLL}" stroke-width="3" stroke-linecap="round" opacity=".7"/>
  <ellipse cx="110" cy="152" rx="40" ry="38" fill="url(#gBelly)"/>
  ${scallops}
  <path d="M110 74 C96 64 66 64 62 86 C58 110 82 118 110 108 C138 118 162 110 158 86 C154 64 124 64 110 74 Z" fill="${K.pale}"/>
  <path d="M110 74 C96 64 66 64 62 86" fill="none" stroke="${K.periD}" stroke-width="2"/>
  <path d="M110 74 C124 64 154 64 158 86" fill="none" stroke="${K.periD}" stroke-width="2"/>
  ${eye(88, 92, eyes)}${eye(132, 92, eyes)}
  ${lens(88)}${lens(132)}
  <path d="M106 90 q4 -5 8 0" fill="none" ${S}/><path d="M67 90 l-12 -4 M153 90 l12 -4" ${St}/>
  ${blush ? `<ellipse cx="74" cy="114" rx="7" ry="4" fill="${K.blush}" opacity=".45"/><ellipse cx="146" cy="114" rx="7" ry="4" fill="${K.blush}" opacity=".45"/>` : ""}
  ${beakSvg}
  ${wingL}${wingR}
  <path d="M92 194 l-6 9 M100 195 v10 M120 195 v10 M128 194 l6 9" stroke="${K.or}" stroke-width="5" stroke-linecap="round"/>
  ${top}
  </g>
  ${front}${fx}</svg>`;
}

const POSES = {
  accueil: owl({ eyes: "open", beak: "open", wingL: W.waveL, wingR: W.holdR, front: book(128, 178, 54), fx: sparkle(28, 36) + sparkle(196, 34, .7) }),
  dodo: owl({ eyes: "closed", wingL: W.holdL, wingR: W.holdR, back: "", front: "", fx: zzz(166, 46), tilt: 0 })
          .replace('<ellipse cx="110" cy="208"', bookStack(110, 196).replace(/^/, "") + '<ellipse cx="110" cy="999"'),
  perdu: owl({ eyes: "up", wingL: W.restL, wingR: W.headR, fx: Q(36, 48, 1.1) + drop(174, 40), tilt: -4 }),
  stop: owl({ eyes: "side", wingL: W.restL, wingR: W.holdR, front: padlock(150, 166) }),
  panne: owl({ eyes: "swirl", beak: "open", wingL: W.restL, wingR: W.upR, front: wrench(196, 66, -20), fx: drop(40, 44) + `<path d="M60 30 q-6 -8 0 -14 q6 -6 0 -12 M74 26 q-5 -6 0 -11" fill="none" stroke="${K.steel}" stroke-width="3" stroke-linecap="round"/>` }),
  travaux: owl({ eyes: "open", wingL: W.restL, wingR: W.holdR, top: helmet, front: wrench(150, 160, 30) }),
  content: owl({ eyes: "happy", beak: "open", wingL: W.waveL, wingR: W.upR, fx: sparkle(110, 18, .9) + sparkle(30, 150, .7) + sparkle(194, 150, .7) }),
};
// Pour la pose dodo, le hibou repose sur une pile de livres : on remonte tout le perso.
POSES.dodo = POSES.dodo.replace('<g transform="rotate(0 110 200)">', '<g transform="translate(0 -26) scale(1)">')
  .replace('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 220 220"', '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 -14 220 234"');

const out = process.argv[2];
if (out) { fs.mkdirSync(out, { recursive: true }); for (const [k, v] of Object.entries(POSES)) fs.writeFileSync(`${out}/hibou-${k}.svg`, v.replace(/\n\s*/g, "\n")); }
module.exports = { POSES };
