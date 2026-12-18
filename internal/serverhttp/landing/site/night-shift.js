
import * as THREE from './vendor/three.module.min.js';

// ---------- URL & Layout Mode ----------
const params = new URLSearchParams(location.search);
const exportMode = params.get('export'); // 'wide' | 'phone' | null
const isPhoneLayout = exportMode === 'phone' || (!exportMode && window.innerHeight > window.innerWidth);
if (exportMode) {
  document.body.classList.add('export-mode');
  document.body.classList.add(exportMode === 'phone' ? 'layout-phone' : 'layout-wide');
} else if (isPhoneLayout) {
  document.body.classList.add('layout-phone');
}

// Wait for web fonts BEFORE building procedural canvas textures so every 3D sign, card & flap uses condensed typography!
async function waitForFonts() {
  if (!document.fonts) return;
  try {
    await Promise.race([
      Promise.all([
        document.fonts.load('800 48px "Barlow Condensed"'),
        document.fonts.load('700 24px "JetBrains Mono"'),
        document.fonts.ready
      ]),
      new Promise(r => setTimeout(r, 2200))
    ]);
  } catch (_) {}
}

await waitForFonts();

// ---------- Renderer & Scene ----------
const canvas = document.getElementById('stage');
const renderer = new THREE.WebGLRenderer({
  canvas,
  antialias: true,
  powerPreference: 'high-performance',
  preserveDrawingBuffer: true
});
renderer.setPixelRatio(exportMode ? 1 : Math.min(window.devicePixelRatio, 2));
renderer.setSize(window.innerWidth, window.innerHeight);
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFSoftShadowMap;
renderer.toneMapping = THREE.ACESFilmicToneMapping;
renderer.toneMappingExposure = 1.12;
renderer.outputColorSpace = THREE.SRGBColorSpace;

const scene = new THREE.Scene();
scene.background = new THREE.Color('#0c0b0a');
scene.fog = new THREE.Fog('#0c0b0a', 19, 40);

const camera = new THREE.PerspectiveCamera(34, window.innerWidth / window.innerHeight, 0.1, 80);

// ---------- Procedural Canvas Texture Helpers ----------
function makeCanvas(w, h, drawFn) {
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  const ctx = c.getContext('2d');
  drawFn(ctx, w, h);
  const tex = new THREE.CanvasTexture(c);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.anisotropy = 8;
  return tex;
}

function makeBumpCanvas(w, h, drawFn) {
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  const ctx = c.getContext('2d');
  drawFn(ctx, w, h);
  const tex = new THREE.CanvasTexture(c);
  tex.anisotropy = 4;
  return tex;
}

const FONT_DISP = '"Barlow Condensed","Liberation Sans Narrow","Nimbus Sans Narrow",sans-serif';
const FONT_MONO = '"JetBrains Mono","DejaVu Sans Mono",monospace';

// Knurled rubber texture + bump
const knurlTex = makeCanvas(256, 256, (ctx, w, h) => {
  ctx.fillStyle = '#1a1816';
  ctx.fillRect(0, 0, w, h);
  ctx.strokeStyle = '#2d2a26';
  ctx.lineWidth = 2;
  for (let i = -h; i < w + h; i += 10) {
    ctx.beginPath(); ctx.moveTo(i, 0); ctx.lineTo(i + h, h); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(i + h, 0); ctx.lineTo(i, h); ctx.stroke();
  }
  ctx.strokeStyle = '#090807';
  ctx.lineWidth = 1.5;
  for (let i = -h; i < w + h; i += 10) {
    ctx.beginPath(); ctx.moveTo(i + 4, 0); ctx.lineTo(i + h + 4, h); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(i + h + 4, 0); ctx.lineTo(i + 4, h); ctx.stroke();
  }
});
knurlTex.wrapS = knurlTex.wrapT = THREE.RepeatWrapping;
knurlTex.repeat.set(6, 2);

const knurlBump = makeBumpCanvas(256, 256, (ctx, w, h) => {
  ctx.fillStyle = '#606060';
  ctx.fillRect(0, 0, w, h);
  ctx.strokeStyle = '#d4d4d4';
  ctx.lineWidth = 3;
  for (let i = -h; i < w + h; i += 10) {
    ctx.beginPath(); ctx.moveTo(i, 0); ctx.lineTo(i + h, h); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(i + h, 0); ctx.lineTo(i, h); ctx.stroke();
  }
});
knurlBump.wrapS = knurlBump.wrapT = THREE.RepeatWrapping;
knurlBump.repeat.set(6, 2);

// Monochrome hazard stripe texture (TheWarRoom signature)
const hazardTex = makeCanvas(512, 64, (ctx, w, h) => {
  ctx.fillStyle = '#0b0a09';
  ctx.fillRect(0, 0, w, h);
  ctx.fillStyle = '#d4cec3';
  for (let x = -h; x < w + h; x += 28) {
    ctx.beginPath();
    ctx.moveTo(x, h); ctx.lineTo(x + 14, h);
    ctx.lineTo(x + 14 + h * 0.7, 0); ctx.lineTo(x + h * 0.7, 0);
    ctx.closePath(); ctx.fill();
  }
});
hazardTex.wrapS = hazardTex.wrapT = THREE.RepeatWrapping;

// True-green War Room football field felt texture
const fieldTex = makeCanvas(2048, 1024, (ctx, w, h) => {
  ctx.fillStyle = '#1b4523';
  ctx.fillRect(0, 0, w, h);

  const padX = 110, padY = 66;
  const fw = w - padX * 2, fh = h - padY * 2;
  const ezW = fw * 0.105;
  const playX = padX + ezW;
  const playW = fw - ezW * 2;

  for (let i = 0; i < 10; i++) {
    ctx.fillStyle = i % 2 === 0 ? '#1e4b26' : '#184020';
    ctx.fillRect(playX + (playW / 10) * i, padY, playW / 10, fh);
  }

  // Endzones darker green + diagonal hatch
  ctx.fillStyle = '#133118';
  ctx.fillRect(padX, padY, ezW, fh);
  ctx.fillRect(playX + playW, padY, ezW, fh);

  ctx.save();
  ctx.strokeStyle = 'rgba(222,232,218,0.12)';
  ctx.lineWidth = 3;
  for (const ex of [padX, playX + playW]) {
    ctx.beginPath();
    ctx.rect(ex, padY, ezW, fh);
    ctx.clip();
    for (let d = -fh; d < ezW + fh; d += 26) {
      ctx.beginPath(); ctx.moveTo(ex + d, padY); ctx.lineTo(ex + d + fh, padY + fh); ctx.stroke();
    }
    ctx.restore();
    ctx.save();
  }
  ctx.restore();

  // Tactile felt fiber grain
  for (let i = 0; i < 18000; i++) {
    const gx = Math.random() * w;
    const gy = Math.random() * h;
    ctx.fillStyle = Math.random() > 0.5 ? 'rgba(255,255,255,0.035)' : 'rgba(0,0,0,0.08)';
    ctx.fillRect(gx, gy, 2, 2);
  }

  // Perimeter chalk boundary
  ctx.strokeStyle = 'rgba(235,232,222,0.84)';
  ctx.lineWidth = 6;
  ctx.strokeRect(padX, padY, fw, fh);

  // Goal lines & 10-yard lines
  for (let i = 0; i <= 10; i++) {
    const x = playX + (playW / 10) * i;
    ctx.strokeStyle = (i === 0 || i === 10 || i === 5) ? 'rgba(238,234,224,0.88)' : 'rgba(230,228,218,0.52)';
    ctx.lineWidth = (i === 0 || i === 10 || i === 5) ? 5 : 3;
    ctx.beginPath(); ctx.moveTo(x, padY); ctx.lineTo(x, padY + fh); ctx.stroke();
  }

  // 5-yard ticks and hash marks
  ctx.strokeStyle = 'rgba(230,228,218,0.44)';
  ctx.lineWidth = 2.5;
  for (let y5 = 1; y5 < 20; y5 += 2) {
    const x = playX + (playW / 20) * y5;
    ctx.beginPath(); ctx.moveTo(x, padY); ctx.lineTo(x, padY + fh); ctx.stroke();
  }
  for (let y1 = 1; y1 < 100; y1++) {
    if (y1 % 5 === 0) continue;
    const x = playX + (playW / 100) * y1;
    ctx.beginPath();
    ctx.moveTo(x, padY + fh * 0.36); ctx.lineTo(x, padY + fh * 0.385);
    ctx.moveTo(x, padY + fh * 0.615); ctx.lineTo(x, padY + fh * 0.64);
    ctx.stroke();
  }

  // Yard numbers
  ctx.fillStyle = 'rgba(236,232,222,0.74)';
  ctx.font = `800 62px ${FONT_DISP}`;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  const nums = ['10','20','30','40','50','40','30','20','10'];
  nums.forEach((n, idx) => {
    const x = playX + (playW / 10) * (idx + 1);
    ctx.fillText(n, x, padY + 92);
    ctx.fillText(n, x, padY + fh - 92);
  });

  // Endzone stencils
  ctx.save();
  ctx.fillStyle = 'rgba(236,232,222,0.58)';
  ctx.font = `800 92px ${FONT_DISP}`;
  ctx.translate(padX + ezW * 0.5, h * 0.5);
  ctx.rotate(-Math.PI / 2);
  ctx.fillText('WAR ROOM', 0, 0);
  ctx.restore();

  ctx.save();
  ctx.fillStyle = 'rgba(236,232,222,0.58)';
  ctx.font = `800 84px ${FONT_DISP}`;
  ctx.translate(playX + playW + ezW * 0.5, h * 0.5);
  ctx.rotate(Math.PI / 2);
  ctx.fillText('NIGHT SHIFT', 0, 0);
  ctx.restore();

  // Midfield dashed zone
  ctx.setLineDash([12, 8]);
  ctx.strokeStyle = 'rgba(236,232,222,0.34)';
  ctx.lineWidth = 3;
  ctx.strokeRect(w * 0.41, h * 0.30, w * 0.18, h * 0.40);
  ctx.setLineDash([]);

  // Perimeter 32-franchise ticks along top/bottom apron
  ctx.fillStyle = 'rgba(224,219,208,0.68)';
  ctx.font = `700 22px ${FONT_MONO}`;
  for (let i = 0; i < 16; i++) {
    const x = padX + 45 + (fw - 90) * (i / 15);
    ctx.fillText(String(i + 1).padStart(2, '0'), x, padY - 26);
    ctx.fillText(String(i + 17).padStart(2, '0'), x, padY + fh + 28);
  }
});

// Concrete wall texture
const wallTex = makeCanvas(512, 512, (ctx, w, h) => {
  ctx.fillStyle = '#151311';
  ctx.fillRect(0, 0, w, h);
  for (let i = 0; i < 9000; i++) {
    ctx.fillStyle = Math.random() > 0.5 ? 'rgba(255,250,240,0.022)' : 'rgba(0,0,0,0.06)';
    ctx.fillRect(Math.random() * w, Math.random() * h, 3, 3);
  }
  ctx.strokeStyle = '#0c0b09';
  ctx.lineWidth = 2;
  for (let y = 0; y < h; y += 128) {
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke();
  }
});
wallTex.wrapS = wallTex.wrapT = THREE.RepeatWrapping;
wallTex.repeat.set(4, 2);

// Brushed dark steel texture
const steelTex = makeCanvas(256, 256, (ctx, w, h) => {
  ctx.fillStyle = '#26231f';
  ctx.fillRect(0, 0, w, h);
  for (let y = 0; y < h; y += 2) {
    ctx.fillStyle = y % 4 === 0 ? 'rgba(255,250,240,0.032)' : 'rgba(0,0,0,0.05)';
    ctx.fillRect(0, y, w, 1);
  }
});
steelTex.wrapS = steelTex.wrapT = THREE.RepeatWrapping;

// Player Card texture factory (fake player names only, maxWidth guarded)
function makePlayerCardTexture({ pos, name, contract, tagType, val, note }) {
  return makeCanvas(256, 352, (ctx, w, h) => {
    ctx.fillStyle = '#181613';
    ctx.fillRect(0, 0, w, h);
    ctx.strokeStyle = '#d2cdc4';
    ctx.lineWidth = 7;
    ctx.strokeRect(5, 5, w - 10, h - 10);

    // Top header band
    ctx.fillStyle = '#0d0c0a';
    ctx.fillRect(10, 10, w - 20, 62);
    ctx.fillStyle = '#d2cdc4';
    ctx.fillRect(18, 18, 72, 44);
    ctx.fillStyle = '#090807';
    ctx.font = `800 32px ${FONT_DISP}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(pos, 54, 42, 66);

    ctx.fillStyle = '#eae6df';
    ctx.font = `800 28px ${FONT_MONO}`;
    ctx.textAlign = 'right';
    ctx.fillText(val, w - 20, 42, 130);

    // Contract bar (RFA lime or UFA signal yellow)
    const barColor = tagType === 'RFA' ? '#95ef2d' : tagType === 'UFA' ? '#ffe817' : '#52b878';
    ctx.fillStyle = barColor;
    ctx.fillRect(16, 82, w - 32, 34);
    ctx.fillStyle = '#090807';
    ctx.font = `800 19px ${FONT_MONO}`;
    ctx.textAlign = 'left';
    ctx.fillText(tagType, 24, 100, 70);
    ctx.textAlign = 'right';
    ctx.fillText(contract, w - 24, 100, 135);

    // Player name (condensed + maxWidth guarded)
    ctx.fillStyle = '#eae6df';
    ctx.font = `800 36px ${FONT_DISP}`;
    ctx.textAlign = 'left';
    ctx.fillText(name, 20, 152, w - 40);

    // Mini physical form bars
    const heights = [36, 52, 44, 62, 58];
    heights.forEach((bh, i) => {
      ctx.fillStyle = i >= 3 ? '#c6c0b6' : '#4a4641';
      ctx.fillRect(20 + i * 24, 248 - bh, 18, bh);
    });
    ctx.strokeStyle = '#8c8780';
    ctx.lineWidth = 2;
    ctx.setLineDash([5, 4]);
    ctx.beginPath(); ctx.moveTo(18, 205); ctx.lineTo(142, 205); ctx.stroke();
    ctx.setLineDash([]);

    ctx.fillStyle = '#9b958c';
    ctx.font = `700 14px ${FONT_MONO}`;
    ctx.fillText('OWNER', 154, 198, 82);
    ctx.fillStyle = '#eae6df';
    ctx.font = `800 19px ${FONT_MONO}`;
    ctx.fillText('READ', 154, 222, 82);

    // Bottom stamp strip
    ctx.fillStyle = '#0e0d0b';
    ctx.fillRect(14, h - 72, w - 28, 52);
    ctx.strokeStyle = '#484541';
    ctx.lineWidth = 2;
    ctx.strokeRect(14, h - 72, w - 28, 52);
    ctx.fillStyle = '#d2cdc4';
    ctx.font = `700 17px ${FONT_MONO}`;
    ctx.textAlign = 'center';
    ctx.fillText(note, w / 2, h - 45, w - 40);
  });
}

// Draft pick chip texture
function makePickChipTexture(topTxt, subTxt, ringColor = '#d2cdc4') {
  return makeCanvas(256, 256, (ctx, w, h) => {
    ctx.fillStyle = '#181614';
    ctx.fillRect(0, 0, w, h);
    ctx.strokeStyle = ringColor;
    ctx.lineWidth = 14;
    ctx.beginPath(); ctx.arc(128, 128, 110, 0, Math.PI * 2); ctx.stroke();

    ctx.fillStyle = '#0a0908';
    for (let i = 0; i < 12; i++) {
      const a = (i / 12) * Math.PI * 2;
      ctx.save();
      ctx.translate(128 + Math.cos(a) * 110, 128 + Math.sin(a) * 110);
      ctx.rotate(a);
      ctx.fillRect(-10, -5, 20, 10);
      ctx.restore();
    }

    ctx.strokeStyle = '#5a554e';
    ctx.lineWidth = 3;
    ctx.beginPath(); ctx.arc(128, 128, 86, 0, Math.PI * 2); ctx.stroke();

    ctx.fillStyle = '#eae6df';
    ctx.font = `800 66px ${FONT_DISP}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(topTxt, 128, 110, 145);
    ctx.fillStyle = ringColor;
    ctx.font = `700 26px ${FONT_MONO}`;
    ctx.fillText(subTxt, 128, 162, 130);
  });
}

// Crew unit top stencil texture
function makeUnitTopTexture(label, accent = '#eae6df') {
  return makeCanvas(128, 128, (ctx, w, h) => {
    ctx.fillStyle = '#1d1b18';
    ctx.fillRect(0, 0, w, h);
    ctx.strokeStyle = '#7c766d';
    ctx.lineWidth = 6;
    ctx.beginPath(); ctx.arc(64, 64, 54, 0, Math.PI * 2); ctx.stroke();
    ctx.fillStyle = accent;
    ctx.fillRect(56, 12, 16, 14);
    ctx.fillStyle = '#eae6df';
    ctx.font = `800 30px ${FONT_MONO}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(label, 64, 68, 92);
  });
}

// Morning Dossier cover texture
function makeDossierTexture(stamped) {
  return makeCanvas(512, 640, (ctx, w, h) => {
    ctx.fillStyle = '#bfa270';
    ctx.fillRect(0, 0, w, h);
    for (let i = 0; i < 6000; i++) {
      ctx.fillStyle = Math.random() > 0.5 ? 'rgba(255,255,255,0.05)' : 'rgba(40,28,12,0.06)';
      ctx.fillRect(Math.random() * w, Math.random() * h, 2, 2);
    }

    ctx.fillStyle = '#1b1815';
    ctx.fillRect(0, 0, 56, h);
    ctx.fillStyle = '#3a342e';
    ctx.fillRect(54, 0, 4, h);

    ctx.fillStyle = '#161412';
    ctx.fillRect(76, 34, w - 104, 112);
    ctx.fillStyle = '#eae6df';
    ctx.font = `800 54px ${FONT_DISP}`;
    ctx.textAlign = 'left';
    ctx.fillText('MORNING DOSSIER', 94, 90, w - 140);
    ctx.fillStyle = '#cfc9be';
    ctx.font = `700 18px ${FONT_MONO}`;
    ctx.fillText('NIGHT SHIFT BRIEF · 06:00', 94, 126, w - 140);

    ctx.strokeStyle = '#3b2f1f';
    ctx.lineWidth = 3;
    const rows = [
      '01  ORPHAN AUTOPILOT ..... VERIFIED',
      '02  SPLIT VOTE RULINGS ... SIGNED',
      '03  32-TEAM OFFSEASON .... SIMMED',
      '04  LEAGUE PAPER + SCOUT . ATTACHED'
    ];
    ctx.font = `700 16px ${FONT_MONO}`;
    ctx.fillStyle = '#201911';
    rows.forEach((r, idx) => {
      const y = 198 + idx * 52;
      ctx.fillText(r, 82, y, w - 114);
      ctx.beginPath(); ctx.moveTo(82, y + 14); ctx.lineTo(w - 32, y + 14); ctx.stroke();
    });

    ctx.strokeStyle = '#1b1815';
    ctx.lineWidth = 4;
    ctx.strokeRect(82, 422, w - 114, 168);
    ctx.fillStyle = '#201911';
    ctx.font = `700 15px ${FONT_MONO}`;
    ctx.fillText('CHAIN: CREW → CAPTAIN → JUDGE', 98, 454, w - 146);
    ctx.fillText('FRANCHISES COVERED: 32 / 32', 98, 482, w - 146);

    if (stamped) {
      ctx.save();
      ctx.translate(290, 514);
      ctx.rotate(-0.14);
      ctx.strokeStyle = '#a81f22';
      ctx.lineWidth = 10;
      ctx.strokeRect(-146, -54, 292, 108);
      ctx.lineWidth = 3;
      ctx.strokeRect(-136, -44, 272, 88);
      ctx.fillStyle = '#a81f22';
      ctx.font = `800 94px ${FONT_DISP}`;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText('READY', 0, 5, 250);
      for (let i = 0; i < 200; i++) {
        ctx.fillStyle = 'rgba(191,162,112,0.52)';
        ctx.fillRect(-145 + Math.random() * 290, -52 + Math.random() * 104, 3, 2);
      }
      ctx.restore();
    }
  });
}

// League Newspaper ("THE MORNING WIRE") texture
const newspaperTex = makeCanvas(512, 640, (ctx, w, h) => {
  ctx.fillStyle = '#d4ccb8';
  ctx.fillRect(0, 0, w, h);
  for (let i = 0; i < 4500; i++) {
    ctx.fillStyle = Math.random() > 0.5 ? 'rgba(255,255,255,0.05)' : 'rgba(0,0,0,0.05)';
    ctx.fillRect(Math.random() * w, Math.random() * h, 2, 2);
  }
  ctx.fillStyle = '#141210';
  ctx.fillRect(24, 24, w - 48, 8);
  ctx.font = `800 64px ${FONT_DISP}`;
  ctx.textAlign = 'center';
  ctx.fillText('THE MORNING WIRE', w / 2, 86, w - 56);
  ctx.fillRect(24, 100, w - 48, 4);
  ctx.font = `700 15px ${FONT_MONO}`;
  ctx.fillText('32-TEAM DYNASTY EDITION · 06:00', w / 2, 124, w - 56);
  ctx.fillRect(24, 136, w - 48, 2);

  ctx.textAlign = 'left';
  ctx.font = `800 42px ${FONT_DISP}`;
  ctx.fillText('OVERNIGHT MARKET &', 28, 182, w - 56);
  ctx.fillText('ROOKIE BOARD UPDATE', 28, 222, w - 56);

  ctx.fillStyle = '#25221e';
  ctx.fillRect(28, 242, 255, 150);
  ctx.strokeStyle = '#d4ccb8';
  ctx.lineWidth = 2;
  ctx.strokeRect(36, 250, 239, 134);
  ctx.fillStyle = '#d4ccb8';
  ctx.font = `700 18px ${FONT_MONO}`;
  ctx.fillText('SCOUTING BRIEF', 52, 322, 210);

  ctx.fillStyle = '#332f2a';
  for (let y = 248; y < 595; y += 14) {
    if (y < 405) {
      ctx.fillRect(298, y, 186, 6);
    } else {
      ctx.fillRect(28, y, 142, 6);
      ctx.fillRect(184, y, 142, 6);
      ctx.fillRect(340, y, 144, 6);
    }
  }
});

// Wall 32-franchise league board texture
const leagueWallTex = makeCanvas(1024, 420, (ctx, w, h) => {
  ctx.fillStyle = '#12110f';
  ctx.fillRect(0, 0, w, h);
  ctx.strokeStyle = '#484541';
  ctx.lineWidth = 6;
  ctx.strokeRect(8, 8, w - 16, h - 16);

  ctx.fillStyle = '#1e1b18';
  ctx.fillRect(16, 16, w - 32, 54);
  ctx.fillStyle = '#d2cdc4';
  ctx.font = `800 36px ${FONT_DISP}`;
  ctx.textAlign = 'left';
  ctx.fillText('32-TEAM DYNASTY MATRIX · OVERNIGHT COVERAGE', 32, 54, 700);
  ctx.textAlign = 'right';
  ctx.fillStyle = '#52b878';
  ctx.font = `700 22px ${FONT_MONO}`;
  ctx.fillText('32 / 32 ACTIVE', w - 32, 52, 240);

  const cols = 8, rows = 4;
  const gx = 28, gy = 88, gw = (w - 56) / cols, gh = (h - 110) / rows;
  const statuses = [0,0,1,0,2,0,0,0, 0,1,0,0,0,0,2,0, 0,0,0,1,0,0,0,0, 2,0,0,0,0,1,0,0];
  for (let r = 0; r < rows; r++) {
    for (let c = 0; c < cols; c++) {
      const idx = r * cols + c;
      const x = gx + c * gw + 4;
      const y = gy + r * gh + 4;
      const bw = gw - 8, bh = gh - 8;
      ctx.fillStyle = '#191714';
      ctx.fillRect(x, y, bw, bh);
      ctx.strokeStyle = '#3a3733';
      ctx.lineWidth = 2;
      ctx.strokeRect(x, y, bw, bh);

      const st = statuses[idx];
      ctx.fillStyle = st === 1 ? '#e59a28' : st === 2 ? '#52b878' : '#7a756c';
      ctx.fillRect(x, y, 7, bh);

      ctx.fillStyle = '#d8d3c9';
      ctx.font = `700 17px ${FONT_MONO}`;
      ctx.textAlign = 'left';
      ctx.fillText('F-' + String(idx + 1).padStart(2, '0'), x + 15, y + 28, bw - 20);
      ctx.fillStyle = '#8b857c';
      ctx.font = `600 12px ${FONT_MONO}`;
      ctx.fillText(st === 1 ? 'AUTOPILOT' : st === 2 ? 'BID CHECK' : 'SIMMED', x + 15, y + 50, bw - 20);
    }
  }
});

// Split-Flap board row helper (strictly fitted inside 3 crisp compartments!)
function makeFlapRowTexture(leftTxt, scoreTxt, statusTxt, statusAccent) {
  return makeCanvas(1024, 112, (ctx, w, h) => {
    ctx.fillStyle = '#0c0b0a';
    ctx.fillRect(0, 0, w, h);

    const boxes = [
      { x: 12, w: 548 },
      { x: 574, w: 176 },
      { x: 764, w: 248 }
    ];
    boxes.forEach(b => {
      ctx.fillStyle = '#181614';
      ctx.fillRect(b.x, 8, b.w, h - 16);
      ctx.strokeStyle = '#403d38';
      ctx.lineWidth = 3;
      ctx.strokeRect(b.x, 8, b.w, h - 16);
      ctx.fillStyle = '#050504';
      ctx.fillRect(b.x, h / 2 - 2, b.w, 4);
      ctx.fillStyle = '#9a865e';
      ctx.fillRect(b.x + 5, h / 2 - 5, 6, 10);
      ctx.fillRect(b.x + b.w - 11, h / 2 - 5, 6, 10);
    });

    ctx.fillStyle = statusAccent;
    ctx.fillRect(764, 8, 12, h - 16);

    ctx.textBaseline = 'middle';
    ctx.fillStyle = '#ece8e0';
    ctx.font = `800 50px ${FONT_DISP}`;
    ctx.textAlign = 'left';
    ctx.fillText(leftTxt, 30, h / 2 + 2, 514);

    ctx.font = `800 44px ${FONT_MONO}`;
    ctx.textAlign = 'center';
    ctx.fillStyle = '#f2eee6';
    ctx.fillText(scoreTxt, 574 + 88, h / 2 + 2, 154);

    ctx.font = `800 46px ${FONT_DISP}`;
    ctx.fillStyle = statusAccent;
    ctx.fillText(statusTxt, 764 + 132, h / 2 + 2, 214);
  });
}

// ---------- Shared Materials ----------
const matIron = new THREE.MeshStandardMaterial({
  color: '#282521', map: steelTex, roughness: 0.54, metalness: 0.72
});
const matDarkSteel = new THREE.MeshStandardMaterial({
  color: '#191714', roughness: 0.62, metalness: 0.62
});
const matBrass = new THREE.MeshStandardMaterial({
  color: '#c29f58', roughness: 0.32, metalness: 0.85
});
const matKnurl = new THREE.MeshStandardMaterial({
  map: knurlTex, bumpMap: knurlBump, bumpScale: 0.035, roughness: 0.86, metalness: 0.1
});
const matHazard = new THREE.MeshStandardMaterial({
  map: hazardTex, roughness: 0.62, metalness: 0.15
});
const matWalnut = new THREE.MeshStandardMaterial({
  color: '#3c2a1d', roughness: 0.58, metalness: 0.08
});

// ---------- 1. ARCHITECTURE: SMOKY BRIEFING ROOM ----------
const roomGroup = new THREE.Group();
scene.add(roomGroup);

const floor = new THREE.Mesh(
  new THREE.PlaneGeometry(38, 32),
  new THREE.MeshStandardMaterial({ color: '#11100e', roughness: 0.92, metalness: 0.05 })
);
floor.rotation.x = -Math.PI / 2;
floor.position.y = -2.2;
floor.receiveShadow = true;
roomGroup.add(floor);

const backWall = new THREE.Mesh(
  new THREE.PlaneGeometry(36, 16),
  new THREE.MeshStandardMaterial({ map: wallTex, roughness: 0.9, metalness: 0.06 })
);
backWall.position.set(0, 4.8, -6.2);
backWall.receiveShadow = true;
roomGroup.add(backWall);

const rightWall = new THREE.Mesh(
  new THREE.PlaneGeometry(24, 16),
  new THREE.MeshStandardMaterial({ map: wallTex, roughness: 0.9, metalness: 0.06 })
);
rightWall.rotation.y = -Math.PI / 2;
rightWall.position.set(9.4, 4.8, 0);
rightWall.receiveShadow = true;
roomGroup.add(rightWall);

for (const x of [-8.4, -3.8, 3.8, 8.6]) {
  const col = new THREE.Mesh(new THREE.BoxGeometry(0.42, 13, 0.48), matDarkSteel);
  col.position.set(x, 4.2, -5.98);
  col.castShadow = true; col.receiveShadow = true;
  roomGroup.add(col);
}
const girder = new THREE.Mesh(new THREE.BoxGeometry(24, 0.42, 0.55), matDarkSteel);
girder.position.set(0, 6.9, -5.9);
roomGroup.add(girder);

// 32-Team League Matrix Board on back-center wall (subtle backdrop above the table)
const wallBoardFrame = new THREE.Mesh(new THREE.BoxGeometry(6.2, 2.35, 0.16), matIron);
wallBoardFrame.position.set(0.3, 3.65, -6.02);
roomGroup.add(wallBoardFrame);

const wallBoardFace = new THREE.Mesh(
  new THREE.PlaneGeometry(5.98, 2.15),
  new THREE.MeshStandardMaterial({ map: leagueWallTex, roughness: 0.78, metalness: 0.15 })
);
wallBoardFace.position.set(0.3, 3.65, -5.93);
roomGroup.add(wallBoardFace);

// Louvered Industrial Window on right wall (dawn light enters here!)
const windowGroup = new THREE.Group();
windowGroup.position.set(9.28, 3.35, -0.85);
windowGroup.rotation.y = -Math.PI / 2;
roomGroup.add(windowGroup);

const winBackMat = new THREE.MeshBasicMaterial({ color: '#1b2029' });
const winBack = new THREE.Mesh(new THREE.PlaneGeometry(4.4, 3.6), winBackMat);
winBack.position.z = -0.06;
windowGroup.add(winBack);

[
  [4.7, 0.2, 0.24, 0, 1.85, 0],
  [4.7, 0.2, 0.24, 0, -1.85, 0],
  [0.2, 3.9, 0.24, -2.25, 0, 0],
  [0.2, 3.9, 0.24, 2.25, 0, 0]
].forEach(([w, h, d, x, y, z]) => {
  const b = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), matDarkSteel);
  b.position.set(x, y, z);
  windowGroup.add(b);
});
for (let i = 0; i < 11; i++) {
  const slat = new THREE.Mesh(new THREE.BoxGeometry(4.3, 0.17, 0.05), matDarkSteel);
  slat.position.set(0, -1.55 + i * 0.31, 0.06);
  slat.rotation.x = 0.42;
  slat.castShadow = true;
  windowGroup.add(slat);
}

// ---------- 2. OVERHEAD SINGLE INDUSTRIAL WORK LAMP (VISIBLE IN HERO FRAME!) ----------
const lampGroup = new THREE.Group();
lampGroup.position.set(0.25, 4.22, 0.15);
scene.add(lampGroup);

const pipe = new THREE.Mesh(new THREE.CylinderGeometry(0.055, 0.055, 4.2, 12), matDarkSteel);
pipe.position.y = 2.1;
lampGroup.add(pipe);

const shadePts = [
  new THREE.Vector2(0.16, 0.56),
  new THREE.Vector2(0.24, 0.38),
  new THREE.Vector2(0.58, 0.15),
  new THREE.Vector2(0.96, -0.19),
  new THREE.Vector2(1.02, -0.23)
];
const shadeOuter = new THREE.Mesh(
  new THREE.LatheGeometry(shadePts, 36),
  new THREE.MeshStandardMaterial({ color: '#262320', roughness: 0.38, metalness: 0.72, side: THREE.DoubleSide })
);
lampGroup.add(shadeOuter);

// Crisp brass bottom rim lip on lamp shade so silhouette catches light cleanly
const shadeRim = new THREE.Mesh(new THREE.TorusGeometry(0.99, 0.028, 12, 36), matBrass);
shadeRim.rotation.x = Math.PI / 2;
shadeRim.position.y = -0.21;
lampGroup.add(shadeRim);

// Monochrome hazard trim ring around lamp collar
const lampRing = new THREE.Mesh(new THREE.CylinderGeometry(0.26, 0.30, 0.12, 24), matHazard);
lampRing.position.y = 0.36;
lampGroup.add(lampRing);

const shadeInner = new THREE.Mesh(
  new THREE.ConeGeometry(0.94, 0.46, 36, 1, true),
  new THREE.MeshStandardMaterial({ color: '#ead8b6', emissive: '#755628', emissiveIntensity: 0.6, roughness: 0.55, side: THREE.BackSide })
);
shadeInner.position.y = -0.02;
lampGroup.add(shadeInner);

const bulb = new THREE.Mesh(
  new THREE.SphereGeometry(0.14, 16, 12),
  new THREE.MeshBasicMaterial({ color: '#fff2d6' })
);
bulb.position.y = -0.09;
lampGroup.add(bulb);

const brassCap = new THREE.Mesh(new THREE.CylinderGeometry(0.18, 0.21, 0.24, 16), matBrass);
brassCap.position.y = 0.50;
lampGroup.add(brassCap);

// ---------- 3. HEAVY COMMAND TABLE (CENTERPIECE) ----------
const tableGroup = new THREE.Group();
scene.add(tableGroup);

const TABLE_W = 9.0, TABLE_D = 5.4, TABLE_Y = 0.0;

const tableChassis = new THREE.Mesh(new THREE.BoxGeometry(TABLE_W, 0.48, TABLE_D), matIron);
tableChassis.position.set(0, TABLE_Y - 0.26, 0);
tableChassis.castShadow = true; tableChassis.receiveShadow = true;
tableGroup.add(tableChassis);

const railThick = 0.26, railH = 0.56;
const railFBGeo = new THREE.BoxGeometry(TABLE_W + railThick * 2, railH, railThick);
const railLRGeo = new THREE.BoxGeometry(railThick, railH, TABLE_D);

[
  [railFBGeo, 0, TABLE_Y - 0.22, TABLE_D / 2 + railThick / 2],
  [railFBGeo, 0, TABLE_Y - 0.22, -TABLE_D / 2 - railThick / 2],
  [railLRGeo, -TABLE_W / 2 - railThick / 2, TABLE_Y - 0.22, 0],
  [railLRGeo, TABLE_W / 2 + railThick / 2, TABLE_Y - 0.22, 0]
].forEach(([geo, x, y, z]) => {
  const m = new THREE.Mesh(geo, matKnurl);
  m.position.set(x, y, z);
  m.castShadow = true; m.receiveShadow = true;
  tableGroup.add(m);
});

const hazFrontL = new THREE.Mesh(new THREE.BoxGeometry(1.75, 0.14, 0.05), matHazard);
hazFrontL.position.set(-3.3, TABLE_Y - 0.12, TABLE_D / 2 + railThick + 0.02);
tableGroup.add(hazFrontL);

const hazFrontR = new THREE.Mesh(new THREE.BoxGeometry(1.75, 0.14, 0.05), matHazard);
hazFrontR.position.set(3.3, TABLE_Y - 0.12, TABLE_D / 2 + railThick + 0.02);
tableGroup.add(hazFrontR);

for (const sx of [-1, 1]) {
  for (const sz of [-1, 1]) {
    const bolt = new THREE.Mesh(new THREE.CylinderGeometry(0.065, 0.065, 0.06, 6), matBrass);
    bolt.position.set(sx * (TABLE_W / 2 + 0.12), TABLE_Y + 0.07, sz * (TABLE_D / 2 + 0.12));
    tableGroup.add(bolt);
  }
}

for (const sx of [-3.9, 3.9]) {
  for (const sz of [-2.2, 2.2]) {
    const leg = new THREE.Mesh(new THREE.BoxGeometry(0.32, 1.9, 0.32), matDarkSteel);
    leg.position.set(sx, -1.25, sz);
    leg.castShadow = true; leg.receiveShadow = true;
    tableGroup.add(leg);
  }
}

const fieldMesh = new THREE.Mesh(
  new THREE.PlaneGeometry(TABLE_W - 0.22, TABLE_D - 0.22),
  new THREE.MeshStandardMaterial({ map: fieldTex, roughness: 0.94, metalness: 0.0 })
);
fieldMesh.rotation.x = -Math.PI / 2;
fieldMesh.position.y = TABLE_Y + 0.005;
fieldMesh.receiveShadow = true;
tableGroup.add(fieldMesh);

// ---------- 4. STATION 01: TACTILE FIELD OBJECTS & THE CREW ----------
const propGroup = new THREE.Group();
scene.add(propGroup);

// Orphan Autopilot Tray (front-left)
const autoTray = new THREE.Group();
autoTray.position.set(-2.95, 0.01, 1.48);
autoTray.rotation.y = 0.06;
propGroup.add(autoTray);

const trayBase = new THREE.Mesh(new THREE.BoxGeometry(1.96, 0.08, 1.32), matIron);
trayBase.position.y = 0.04; trayBase.castShadow = true; trayBase.receiveShadow = true;
autoTray.add(trayBase);

const trayLabelTex = makeCanvas(384, 72, (ctx, w, h) => {
  ctx.fillStyle = '#0c0b0a'; ctx.fillRect(0, 0, w, h);
  ctx.fillStyle = '#52b878'; ctx.fillRect(0, 0, 14, h);
  ctx.fillStyle = '#eae6df';
  ctx.font = `800 34px ${FONT_DISP}`;
  ctx.textBaseline = 'middle';
  ctx.fillText('ORPHAN · AUTOPILOT ON', 26, h / 2 + 2, w - 40);
});
const trayPlate = new THREE.Mesh(
  new THREE.PlaneGeometry(1.76, 0.28),
  new THREE.MeshStandardMaterial({ map: trayLabelTex, roughness: 0.55 })
);
trayPlate.rotation.x = -Math.PI / 2;
trayPlate.position.set(0, 0.085, 0.48);
autoTray.add(trayPlate);

const swBase = new THREE.Mesh(new THREE.CylinderGeometry(0.06, 0.07, 0.05, 12), matBrass);
swBase.position.set(0.82, 0.1, 0.48);
autoTray.add(swBase);
const swLever = new THREE.Mesh(new THREE.CylinderGeometry(0.02, 0.025, 0.14, 10), matBrass);
swLever.position.set(0.82, 0.16, 0.45);
swLever.rotation.x = -0.35;
autoTray.add(swLever);

// Offseason Sim Slate (front-center-left)
const simSlateTex = makeCanvas(512, 320, (ctx, w, h) => {
  ctx.fillStyle = '#151311'; ctx.fillRect(0, 0, w, h);
  ctx.strokeStyle = '#d2cdc4'; ctx.lineWidth = 6; ctx.strokeRect(6, 6, w - 12, h - 12);
  ctx.fillStyle = '#d2cdc4'; ctx.fillRect(12, 12, w - 24, 48);
  ctx.fillStyle = '#0a0908'; ctx.font = `800 34px ${FONT_DISP}`;
  ctx.fillText('OFFSEASON SIM · TURN 04', 24, 47, w - 48);
  ctx.fillStyle = '#b8b3aa'; ctx.font = `700 17px ${FONT_MONO}`;
  ctx.fillText('CAP ROOM   $28.4M  [████████░░]', 24, 102, w - 48);
  ctx.fillText('BID TREE   14 OWNER RESPONSES', 24, 140, w - 48);
  ctx.fillText('DRAFT SIM  1.04 → TRADE DOWN', 24, 178, w - 48);
  ctx.fillStyle = '#52b878'; ctx.fillRect(24, 214, 206, 46);
  ctx.fillStyle = '#090807'; ctx.font = `800 28px ${FONT_DISP}`;
  ctx.fillText('BRANCH +14.2 VAL', 36, 246, 182);
  ctx.fillStyle = '#e59a28'; ctx.fillRect(244, 214, 244, 46);
  ctx.fillStyle = '#090807';
  ctx.fillText('32-TEAM REACTION MAP', 256, 246, 220);
});
const simSlate = new THREE.Mesh(
  new THREE.BoxGeometry(1.78, 0.07, 1.12),
  [matIron, matIron, new THREE.MeshStandardMaterial({ map: simSlateTex, roughness: 0.65 }), matIron, matIron, matIron]
);
simSlate.position.set(-0.62, 0.04, 1.56);
simSlate.rotation.y = -0.05;
simSlate.castShadow = true; simSlate.receiveShadow = true;
propGroup.add(simSlate);

// Physical Player Cards (spaced cleanly so crew units push alongside without clipping!)
const playerCardsData = [
  { pos: 'QB', name: 'M. HALVERSON', contract: '$14.2M', tagType: 'UFA', val: '91', note: 'AUTOPILOT BID', x: -3.28, z: 1.32, ry: 0.08, y: 0.11 },
  { pos: 'WR', name: 'R. DELGADO',   contract: 'ROOKIE', tagType: 'RFA', val: '88', note: 'SCOUT GRADE A-', x: -2.48, z: 1.32, ry: -0.04, y: 0.11 },
  { pos: 'RB', name: 'D. KOWALSKI',  contract: '$8.6M',  tagType: 'RFA', val: '84', note: 'TRADE BLOCK',   x: -1.72, z: -0.18, ry: 0.14, y: 0.03 },
  { pos: 'EDGE', name: 'T. ALDRIDGE',contract: '$11.0M', tagType: 'UFA', val: '86', note: 'CREW CHECK',    x: -0.18, z: -0.68, ry: -0.10, y: 0.03 },
  { pos: 'TE', name: 'K. VOS',       contract: '$5.4M',  tagType: 'RFA', val: '79', note: 'CAP FIT OK',    x: -2.92, z: -0.58, ry: 0.22, y: 0.03 },
  { pos: 'WR', name: 'B. CORRIGAN',  contract: '$12.8M', tagType: 'UFA', val: '85', note: 'OWNER COMP',    x: 0.92,  z: 0.34,  ry: -0.18, y: 0.03 },
  { pos: 'CB', name: 'C. MARLOWE',   contract: '$6.2M',  tagType: 'RFA', val: '81', note: 'EXTENSION',     x: -1.02, z: 0.56,  ry: 0.08, y: 0.03 },
  { pos: 'QB', name: 'S. PENDLETON', contract: 'ROOKIE', tagType: 'RFA', val: '83', note: 'DRAFT BOARD',   x: 0.52,  z: -1.35, ry: 0.10, y: 0.03 }
];

const cardGeo = new THREE.BoxGeometry(0.66, 0.04, 0.92);
const cardEdgeMat = new THREE.MeshStandardMaterial({ color: '#d2cdc4', roughness: 0.7 });
const movableCards = [];

playerCardsData.forEach((d, idx) => {
  const faceMat = new THREE.MeshStandardMaterial({ map: makePlayerCardTexture(d), roughness: 0.62 });
  const card = new THREE.Mesh(cardGeo, [cardEdgeMat, cardEdgeMat, faceMat, matDarkSteel, cardEdgeMat, cardEdgeMat]);
  card.position.set(d.x, d.y, d.z);
  card.rotation.y = d.ry;
  card.castShadow = true; card.receiveShadow = true;
  propGroup.add(card);
  if (idx >= 2 && idx <= 6) {
    movableCards.push({ mesh: card, baseX: d.x, baseZ: d.z, baseRy: d.ry, phase: idx * 1.3 });
  }
});

// Stacked scouting cards near back-left
for (let s = 0; s < 4; s++) {
  const c = new THREE.Mesh(cardGeo, [cardEdgeMat, cardEdgeMat, matDarkSteel, matDarkSteel, cardEdgeMat, cardEdgeMat]);
  c.position.set(-3.12, 0.025 + s * 0.042, -1.52);
  c.rotation.y = 0.08 + (s - 1.5) * 0.05;
  c.castShadow = true; c.receiveShadow = true;
  propGroup.add(c);
}

// Draft Pick Chips (cleanly spaced in open turf lanes)
const chipConfigs = [
  { top: '1.04', sub: '2027', ring: '#e59a28', x: 0.18,  z: 0.22,  h: 3 },
  { top: '1.19', sub: '2027', ring: '#d2cdc4', x: -0.98, z: -1.12, h: 2 },
  { top: '2.07', sub: '2027', ring: '#52b878', x: -2.18, z: 0.42,  h: 2 },
  { top: '1ST',  sub: '2028', ring: '#e59a28', x: 1.58,  z: -0.32, h: 3 },
  { top: '2ND',  sub: '2028', ring: '#d2cdc4', x: -3.72, z: 0.25,  h: 2 }
];
const chipGeo = new THREE.CylinderGeometry(0.24, 0.25, 0.065, 24);
chipConfigs.forEach(cfg => {
  const topMat = new THREE.MeshStandardMaterial({ map: makePickChipTexture(cfg.top, cfg.sub, cfg.ring), roughness: 0.45, metalness: 0.25 });
  for (let i = 0; i < cfg.h; i++) {
    const chip = new THREE.Mesh(chipGeo, [matBrass, topMat, matDarkSteel]);
    chip.position.set(cfg.x + (i % 2) * 0.015, 0.036 + i * 0.068, cfg.z - (i % 2) * 0.01);
    chip.rotation.y = i * 0.4;
    chip.castShadow = true; chip.receiveShadow = true;
    propGroup.add(chip);
  }
});

// THE CREW: 14 Tactile Machined Tabletop Worker Units (zero card clipping!)
const crewUnits = [];
const crewPaths = [
  [-2.32, -0.22, 0.14,  0.10, 'C01', '#52b878'],
  [-1.58, -1.05, 0.14, -0.10, 'C02', '#eae6df'],
  [-0.95, -0.32, 0.16,  0.10, 'C03', '#52b878'],
  [ 0.42, -0.58, 0.14,  0.12, 'C04', '#e59a28'],
  [ 0.92, -0.52, 0.14, -0.12, 'C05', '#e59a28'],
  [-0.22,  0.66, 0.16, -0.09, 'C06', '#52b878'],
  [-1.68,  0.76, 0.12,  0.10, 'C07', '#eae6df'],
  [-2.78,  0.22, 0.14, -0.10, 'C08', '#52b878'],
  [-3.52, -0.82, 0.12,  0.10, 'C09', '#eae6df'],
  [-0.45, -1.62, 0.16,  0.08, 'C10', '#52b878'],
  [ 1.25, -1.18, 0.14,  0.10, 'C11', '#e59a28'],
  [ 0.72,  1.15, 0.12, -0.12, 'C12', '#52b878'],
  [-2.25, -1.55, 0.14,  0.10, 'C13', '#eae6df'],
  [-3.75, -1.48, 0.10,  0.12, 'C14', '#eae6df']
];

const unitBodyGeo = new THREE.CylinderGeometry(0.18, 0.21, 0.22, 20);
const unitRingGeo = new THREE.CylinderGeometry(0.195, 0.195, 0.045, 20);
const unitNoseGeo = new THREE.BoxGeometry(0.22, 0.09, 0.10);

crewPaths.forEach((p, i) => {
  const g = new THREE.Group();
  const topTex = makeUnitTopTexture(p[4], p[5]);
  const topMat = new THREE.MeshStandardMaterial({ map: topTex, roughness: 0.45, metalness: 0.4 });
  const body = new THREE.Mesh(unitBodyGeo, [matKnurl, topMat, matDarkSteel]);
  body.position.y = 0.11;
  body.castShadow = true; body.receiveShadow = true;
  g.add(body);

  const collar = new THREE.Mesh(unitRingGeo, matBrass);
  collar.position.y = 0.05;
  g.add(collar);

  const nose = new THREE.Mesh(unitNoseGeo, matIron);
  nose.position.set(0, 0.06, 0.21);
  nose.castShadow = true;
  g.add(nose);

  const dot = new THREE.Mesh(
    new THREE.CylinderGeometry(0.032, 0.032, 0.025, 10),
    new THREE.MeshBasicMaterial({ color: p[5] })
  );
  dot.position.set(0, 0.225, 0.11);
  g.add(dot);

  const flagPivot = new THREE.Group();
  flagPivot.position.set(-0.14, 0.19, 0);
  const flagStem = new THREE.Mesh(new THREE.BoxGeometry(0.025, 0.22, 0.025), matBrass);
  flagStem.position.y = 0.11;
  flagPivot.add(flagStem);
  const flagTab = new THREE.Mesh(
    new THREE.BoxGeometry(0.14, 0.09, 0.02),
    new THREE.MeshStandardMaterial({ color: p[5], roughness: 0.5 })
  );
  flagTab.position.set(-0.07, 0.18, 0);
  flagPivot.add(flagTab);
  flagPivot.rotation.z = Math.PI * 0.48;
  g.add(flagPivot);

  g.position.set(p[0], 0.01, p[1]);
  propGroup.add(g);
  crewUnits.push({ group: g, flagPivot, cx: p[0], cz: p[1], mx: p[2], mz: p[3], phase: i * 0.9, speed: 0.65 + (i % 4) * 0.18 });
});

// ---------- 5. STATION 02: SPLIT-FLAP VOTE BOARD (CLEANLY BELOW MASTHEAD!) ----------
const voteBoard = new THREE.Group();
voteBoard.position.set(-1.35, -0.18, -2.88);
voteBoard.rotation.y = 0.14;
scene.add(voteBoard);

for (const sx of [-1.95, 1.95]) {
  const leg = new THREE.Mesh(new THREE.BoxGeometry(0.18, 2.35, 0.22), matDarkSteel);
  leg.position.set(sx, 1.18, 0);
  leg.castShadow = true; leg.receiveShadow = true;
  voteBoard.add(leg);
  const foot = new THREE.Mesh(new THREE.BoxGeometry(0.36, 0.12, 0.44), matIron);
  foot.position.set(sx, 0.22, 0.04);
  voteBoard.add(foot);
}

const boardHousing = new THREE.Mesh(new THREE.BoxGeometry(4.32, 2.12, 0.28), matIron);
boardHousing.position.set(0, 1.92, 0);
boardHousing.castShadow = true; boardHousing.receiveShadow = true;
voteBoard.add(boardHousing);

const boardHazard = new THREE.Mesh(new THREE.BoxGeometry(4.32, 0.13, 0.30), matHazard);
boardHazard.position.set(0, 3.04, 0);
voteBoard.add(boardHazard);

// Header stencil fascia (fitted cleanly left + right with zero collision!)
const boardHeadTex = makeCanvas(1024, 96, (ctx, w, h) => {
  ctx.fillStyle = '#0e0d0b'; ctx.fillRect(0, 0, w, h);
  ctx.fillStyle = '#d2cdc4';
  ctx.font = `800 48px ${FONT_DISP}`;
  ctx.textAlign = 'left';
  ctx.textBaseline = 'middle';
  ctx.fillText('CREW VOTE · MAJORITY RULES', 24, h / 2 + 2, 540);
  ctx.textAlign = 'right';
  ctx.fillStyle = '#e59a28';
  ctx.font = `700 28px ${FONT_MONO}`;
  ctx.fillText('SPLIT → CAPTAIN / JUDGE', w - 24, h / 2 + 2, 410);
});
const boardHeader = new THREE.Mesh(
  new THREE.PlaneGeometry(4.08, 0.35),
  new THREE.MeshStandardMaterial({ map: boardHeadTex, roughness: 0.58 })
);
boardHeader.position.set(0, 2.75, 0.146);
voteBoard.add(boardHeader);

const flapRowsSpec = [
  { l: 'ORPHAN BID · HALVERSON', s: '11–02', st: 'PASS',       c: '#52b878', altS: '09–02', altSt: 'VOTING' },
  { l: 'TRADE · 2027 1.04 PICK', s: '06–06', st: 'SPLIT → UP', c: '#e59a28', altS: '05–06', altSt: 'TALLY' },
  { l: '32-TEAM OFFSEASON SIM',  s: '14–00', st: 'LOCKED',     c: '#d2cdc4', altS: '12–00', altSt: 'CHECK' },
  { l: 'ROOKIE CARD · DELGADO',  s: '10–03', st: 'FILED',      c: '#52b878', altS: '08–03', altSt: 'GRADE' }
];

const animatedFlaps = [];
flapRowsSpec.forEach((row, idx) => {
  const y = 2.29 - idx * 0.41;
  const finalTex = makeFlapRowTexture(row.l, row.s, row.st, row.c);
  const altTex = makeFlapRowTexture(row.l, row.altS, row.altSt, '#9a9387');

  const rowPlate = new THREE.Mesh(
    new THREE.PlaneGeometry(4.08, 0.37),
    new THREE.MeshStandardMaterial({ map: finalTex, roughness: 0.56 })
  );
  rowPlate.position.set(0, y, 0.146);
  voteBoard.add(rowPlate);

  const flapPivot = new THREE.Group();
  flapPivot.position.set(0, y, 0.155);
  const flapMat = new THREE.MeshStandardMaterial({ map: altTex, roughness: 0.55, side: THREE.DoubleSide });
  const flapLeaf = new THREE.Mesh(new THREE.PlaneGeometry(4.06, 0.185), flapMat);
  flapLeaf.position.y = 0.092;
  flapPivot.add(flapLeaf);
  voteBoard.add(flapPivot);

  animatedFlaps.push({ pivot: flapPivot, rowPlate, finalTex, altTex, idx });
});

// ---------- 6. STATION 03: CAPTAIN'S DESK, ELEVATED LIFT & JUDGE'S PODIUM ----------
const commandWing = new THREE.Group();
commandWing.position.set(3.05, 0.0, -1.95);
commandWing.rotation.y = -0.22;
scene.add(commandWing);

const capStand = new THREE.Mesh(new THREE.BoxGeometry(2.72, 1.02, 1.85), matDarkSteel);
capStand.position.set(0, 0.48, 0);
capStand.castShadow = true; capStand.receiveShadow = true;
commandWing.add(capStand);

const capTop = new THREE.Mesh(new THREE.BoxGeometry(2.88, 0.14, 2.02), matWalnut);
capTop.position.set(0, 1.03, 0);
capTop.castShadow = true; capTop.receiveShadow = true;
commandWing.add(capTop);

// Brass Captain nameplate positioned on the right-center front apron so the lifted stack never blocks it!
const capPlateTex = makeCanvas(512, 96, (ctx, w, h) => {
  ctx.fillStyle = '#151310'; ctx.fillRect(0, 0, w, h);
  ctx.strokeStyle = '#c29f58'; ctx.lineWidth = 6; ctx.strokeRect(5, 5, w - 10, h - 10);
  ctx.fillStyle = '#ecd08c';
  ctx.font = `800 50px ${FONT_DISP}`;
  ctx.textAlign = 'center'; ctx.textBaseline = 'middle';
  ctx.fillText('THE CAPTAIN · CHECK', w / 2, h / 2 + 2, w - 36);
});
const capNameplate = new THREE.Mesh(
  new THREE.BoxGeometry(1.78, 0.30, 0.06),
  [matBrass, matBrass, matBrass, matBrass, new THREE.MeshStandardMaterial({ map: capPlateTex, roughness: 0.38 }), matBrass]
);
capNameplate.position.set(0.32, 0.72, 0.96);
commandWing.add(capNameplate);

// The Captain's heavier machined marker unit
const captainUnit = new THREE.Group();
captainUnit.position.set(0.45, 1.10, 0.18);
commandWing.add(captainUnit);

const capBase = new THREE.Mesh(new THREE.CylinderGeometry(0.30, 0.34, 0.36, 24), matIron);
capBase.position.y = 0.18; capBase.castShadow = true;
captainUnit.add(capBase);
const capCrown = new THREE.Mesh(new THREE.CylinderGeometry(0.31, 0.31, 0.08, 24), matBrass);
capCrown.position.y = 0.36;
captainUnit.add(capCrown);
const capTopDisc = new THREE.Mesh(
  new THREE.CylinderGeometry(0.26, 0.26, 0.03, 24),
  new THREE.MeshStandardMaterial({ map: makeUnitTopTexture('CAPT', '#e59a28'), roughness: 0.38, metalness: 0.5 })
);
capTopDisc.position.y = 0.41;
captainUnit.add(capTopDisc);

// Small brass industrial desk lamp on Captain's right corner illuminating Captain & Judge!
const deskLamp = new THREE.Group();
deskLamp.position.set(1.12, 1.10, 0.52);
deskLamp.rotation.y = 0.65;
commandWing.add(deskLamp);
const dlBase = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.19, 0.08, 16), matBrass);
dlBase.position.y = 0.04; deskLamp.add(dlBase);
const dlStem = new THREE.Mesh(new THREE.CylinderGeometry(0.025, 0.025, 0.65, 10), matBrass);
dlStem.position.set(0, 0.34, 0); dlStem.rotation.z = 0.18; deskLamp.add(dlStem);
const dlShade = new THREE.Mesh(new THREE.BoxGeometry(0.42, 0.13, 0.20), matIron);
dlShade.position.set(-0.12, 0.64, 0); dlShade.rotation.z = -0.35; deskLamp.add(dlShade);

// Mechanical Card Elevator Rail lifting the contested SPLIT VOTE stack
const railSlope = new THREE.Group();
railSlope.position.set(0, 0, 0.48);
commandWing.add(railSlope);

// Vertical dumbwaiter: two posts + header beside the desk; the tray rises clear of the desk, then slides onto its top
for (const rz of [-0.62, 0.62]) {
  const post = new THREE.Mesh(new THREE.BoxGeometry(0.07, 1.5, 0.07), matBrass);
  post.position.set(-1.98, 0.75, rz);
  post.castShadow = true;
  railSlope.add(post);
}
const liftHeader = new THREE.Mesh(new THREE.BoxGeometry(0.09, 0.09, 1.33), matBrass);
liftHeader.position.set(-1.98, 1.5, 0);
liftHeader.castShadow = true;
railSlope.add(liftHeader);
const liftLip = new THREE.Mesh(new THREE.BoxGeometry(0.56, 0.03, 1.1), matIron);
liftLip.position.set(-1.66, 1.115, 0);
railSlope.add(liftLip);

const liftCarrier = new THREE.Group();
railSlope.add(liftCarrier);

const carrierTray = new THREE.Mesh(new THREE.BoxGeometry(0.84, 0.07, 1.02), matIron);
carrierTray.castShadow = true; carrierTray.receiveShadow = true;
liftCarrier.add(carrierTray);

const carrierAmberBar = new THREE.Mesh(
  new THREE.BoxGeometry(0.86, 0.04, 0.12),
  new THREE.MeshStandardMaterial({ color: '#e59a28', roughness: 0.45 })
);
carrierAmberBar.position.set(0, 0.04, 0.45);
liftCarrier.add(carrierAmberBar);

const contestedCardTex = makePlayerCardTexture({
  pos: 'SPLIT', name: '1.04 + KOWALSKI', contract: 'VOTE 6-6', tagType: 'UFA', val: 'UP', note: 'TO CAPTAIN'
});
const contestedCardMat = new THREE.MeshStandardMaterial({ map: contestedCardTex, roughness: 0.58 });
for (let k = 0; k < 4; k++) {
  const cc = new THREE.Mesh(cardGeo, [cardEdgeMat, cardEdgeMat, k === 3 ? contestedCardMat : matDarkSteel, matDarkSteel, cardEdgeMat, cardEdgeMat]);
  cc.position.set((k - 1.5) * 0.015, 0.06 + k * 0.045, 0);
  cc.rotation.y = (k - 1.5) * 0.03;
  cc.castShadow = true;
  liftCarrier.add(cc);
}

// THE JUDGE: Elevated Black-Iron Podium + Brass Gavel
const judgeGroup = new THREE.Group();
judgeGroup.position.set(0.92, 0.0, -1.22);
commandWing.add(judgeGroup);

const judgeTower = new THREE.Mesh(new THREE.BoxGeometry(1.78, 1.98, 1.32), matDarkSteel);
judgeTower.position.set(0, 0.99, 0);
judgeTower.castShadow = true; judgeTower.receiveShadow = true;
judgeGroup.add(judgeTower);

const judgeSlab = new THREE.Mesh(new THREE.BoxGeometry(1.92, 0.14, 1.46), matIron);
judgeSlab.position.set(0, 2.02, 0);
judgeSlab.castShadow = true; judgeSlab.receiveShadow = true;
judgeGroup.add(judgeSlab);

// Subtle hazard strip along Judge slab front edge
const judgeHaz = new THREE.Mesh(new THREE.BoxGeometry(1.86, 0.08, 0.04), matHazard);
judgeHaz.position.set(0, 2.02, 0.74);
judgeGroup.add(judgeHaz);

const judgePlateTex = makeCanvas(512, 96, (ctx, w, h) => {
  ctx.fillStyle = '#0d0c0a'; ctx.fillRect(0, 0, w, h);
  ctx.fillStyle = '#d2cdc4'; ctx.fillRect(0, 0, 14, h); ctx.fillRect(w - 14, 0, 14, h);
  ctx.strokeStyle = '#6c665c'; ctx.lineWidth = 4; ctx.strokeRect(4, 4, w - 8, h - 8);
  ctx.fillStyle = '#f2eee6';
  ctx.font = `800 50px ${FONT_DISP}`;
  ctx.textAlign = 'center'; ctx.textBaseline = 'middle';
  ctx.fillText('THE JUDGE · FINAL CALL', w / 2, h / 2 + 2, w - 44);
});
const judgePlate = new THREE.Mesh(
  new THREE.BoxGeometry(1.64, 0.30, 0.06),
  [matBrass, matBrass, matBrass, matBrass, new THREE.MeshStandardMaterial({ map: judgePlateTex, roughness: 0.38 }), matBrass]
);
judgePlate.position.set(0, 1.66, 0.69);
judgeGroup.add(judgePlate);

const gavelBlock = new THREE.Mesh(new THREE.CylinderGeometry(0.28, 0.32, 0.14, 24), matWalnut);
gavelBlock.position.set(-0.22, 2.16, 0.14);
gavelBlock.castShadow = true;
judgeGroup.add(gavelBlock);

const gavelPivot = new THREE.Group();
gavelPivot.position.set(0.44, 2.32, 0.14);
judgeGroup.add(gavelPivot);

const gavelHandle = new THREE.Mesh(new THREE.CylinderGeometry(0.034, 0.04, 0.66, 12), matWalnut);
gavelHandle.rotation.z = Math.PI / 2;
gavelHandle.position.set(-0.33, 0, 0);
gavelPivot.add(gavelHandle);

const gavelHead = new THREE.Mesh(new THREE.CylinderGeometry(0.115, 0.115, 0.36, 16), matBrass);
gavelHead.rotation.x = Math.PI / 2;
gavelHead.position.set(-0.63, 0, 0);
gavelHead.castShadow = true;
gavelPivot.add(gavelHead);

// ---------- 7. STATION 04: MORNING DOSSIER, LEAGUE PAPER & READY STAMP ----------
const dossierStation = new THREE.Group();
dossierStation.position.set(2.58, 0.01, 1.38);
dossierStation.rotation.y = -0.26;
scene.add(dossierStation);

const paperMesh = new THREE.Mesh(
  new THREE.BoxGeometry(1.65, 0.045, 2.02),
  [
    new THREE.MeshStandardMaterial({ color: '#c4bca8', roughness: 0.9 }),
    new THREE.MeshStandardMaterial({ color: '#c4bca8', roughness: 0.9 }),
    new THREE.MeshStandardMaterial({ map: newspaperTex, roughness: 0.88 }),
    new THREE.MeshStandardMaterial({ color: '#b4ac98', roughness: 0.9 }),
    new THREE.MeshStandardMaterial({ color: '#c4bca8', roughness: 0.9 }),
    new THREE.MeshStandardMaterial({ color: '#c4bca8', roughness: 0.9 })
  ]
);
paperMesh.position.set(-0.52, 0.025, 0.06);
paperMesh.rotation.y = 0.16;
paperMesh.castShadow = true; paperMesh.receiveShadow = true;
dossierStation.add(paperMesh);

const dossierTexUnstamped = makeDossierTexture(false);
const dossierTexStamped = makeDossierTexture(true);
const dossierCoverMat = new THREE.MeshStandardMaterial({ map: dossierTexStamped, roughness: 0.82 });
const dossierEdgeMat = new THREE.MeshStandardMaterial({ color: '#9c8256', roughness: 0.86 });
const dossierMesh = new THREE.Mesh(
  new THREE.BoxGeometry(1.56, 0.11, 1.94),
  [dossierEdgeMat, matDarkSteel, dossierCoverMat, dossierEdgeMat, dossierEdgeMat, dossierEdgeMat]
);
dossierMesh.position.set(0.18, 0.095, -0.04);
dossierMesh.castShadow = true; dossierMesh.receiveShadow = true;
dossierStation.add(dossierMesh);

const clasp = new THREE.Mesh(new THREE.BoxGeometry(0.14, 0.13, 0.36), matBrass);
clasp.position.set(0.92, 0.095, -0.04);
dossierStation.add(clasp);

const rookieCardTex = makePlayerCardTexture({
  pos: 'WR', name: 'R. DELGADO', contract: 'ROOKIE', tagType: 'RFA', val: 'A-', note: 'ROOKIE SCOUT'
});
const rookieCard = new THREE.Mesh(
  cardGeo,
  [cardEdgeMat, cardEdgeMat, new THREE.MeshStandardMaterial({ map: rookieCardTex, roughness: 0.62 }), matDarkSteel, cardEdgeMat, cardEdgeMat]
);
rookieCard.position.set(-0.82, 0.14, -0.88);
rookieCard.rotation.y = 0.28;
rookieCard.castShadow = true;
dossierStation.add(rookieCard);

const stampGroup = new THREE.Group();
stampGroup.position.set(1.18, 0.0, 0.56);
dossierStation.add(stampGroup);

const stampBase = new THREE.Mesh(new THREE.BoxGeometry(0.56, 0.12, 0.28), matIron);
stampBase.position.y = 0.06; stampBase.castShadow = true;
stampGroup.add(stampBase);
const stampPad = new THREE.Mesh(
  new THREE.BoxGeometry(0.54, 0.03, 0.26),
  new THREE.MeshStandardMaterial({ color: '#7a191b', roughness: 0.9 })
);
stampPad.position.y = 0.015;
stampGroup.add(stampPad);
const stampNeck = new THREE.Mesh(new THREE.CylinderGeometry(0.06, 0.09, 0.14, 14), matBrass);
stampNeck.position.y = 0.18;
stampGroup.add(stampNeck);
const stampKnob = new THREE.Mesh(new THREE.SphereGeometry(0.12, 16, 12), matWalnut);
stampKnob.scale.set(1, 1.25, 1);
stampKnob.position.y = 0.34; stampKnob.castShadow = true;
stampGroup.add(stampKnob);

// ---------- 8. LIGHTING: SINGLE OVERHEAD WORK LAMP + CAPTAIN/JUDGE TASK LIGHT + DAWN LOUVERS ----------
const hemiLight = new THREE.HemisphereLight('#68655f', '#171411', 0.48);
scene.add(hemiLight);

// Overhead single industrial work light (warm tungsten cone, sharp shadows)
const workSpot = new THREE.SpotLight('#ffdfb0', 54, 22, 0.88, 0.48, 1.32);
workSpot.position.set(0.15, 4.18, 0.15);
workSpot.target.position.set(-0.15, 0, 0.05);
workSpot.castShadow = true;
workSpot.shadow.mapSize.set(2048, 2048);
workSpot.shadow.camera.near = 0.8;
workSpot.shadow.camera.far = 14.0;
workSpot.shadow.bias = -0.0006;
scene.add(workSpot);
scene.add(workSpot.target);

// Subtle cool-slate architectural fill from front-left so iron & rubber knurl stay sculpted
const rimFill = new THREE.DirectionalLight('#93a7bd', 0.72);
rimFill.position.set(-7.5, 5.2, 6.8);
scene.add(rimFill);

// Clean task illumination on Split-Flap Vote Board
const boardLamp = new THREE.SpotLight('#ffe9c7', 19, 8.5, 0.92, 0.62, 1.4);
boardLamp.position.set(-1.1, 3.85, -0.8);
boardLamp.target.position.set(-1.35, 1.85, -2.85);
scene.add(boardLamp);
scene.add(boardLamp.target);

// Focused warm task light on Captain's Desk & Judge's Podium (makes brass plates & gavel read crisply!)
const commandSpot = new THREE.SpotLight('#ffe2b4', 24, 9.5, 0.82, 0.58, 1.35);
commandSpot.position.set(2.3, 4.3, 0.8);
commandSpot.target.position.set(3.25, 1.45, -2.25);
scene.add(commandSpot);
scene.add(commandSpot.target);

// DAWN SUNLIGHT slicing through the right louvered window onto the Morning Dossier!
const dawnSun = new THREE.DirectionalLight('#ffca7a', 0.0);
dawnSun.position.set(13.5, 5.1, -1.0);
dawnSun.target.position.set(1.8, 0.0, 1.2);
dawnSun.castShadow = true;
dawnSun.shadow.mapSize.set(2048, 2048);
dawnSun.shadow.camera.left = -7;
dawnSun.shadow.camera.right = 7;
dawnSun.shadow.camera.top = 7;
dawnSun.shadow.camera.bottom = -5;
dawnSun.shadow.camera.near = 2;
dawnSun.shadow.camera.far = 24;
dawnSun.shadow.bias = -0.0005;
scene.add(dawnSun);
scene.add(dawnSun.target);

// ---------- 9. 3D STATION PIN ANCHORS (ZERO OVERLAP WITH TEXT OR MASTHEAD!) ----------
const pinEls = [0, 1, 2, 3].map(i => document.getElementById('pin-' + i));
const cardEls = [0, 1, 2, 3].map(i => document.getElementById('card-' + i));
const pinAnchors = [
  new THREE.Vector3(-2.55, 0.52, -0.15),  // 01 THE CREW
  new THREE.Vector3(-0.35, 2.98, -2.82),  // 02 SPLIT-FLAP VOTE (top-right of board, safely below masthead!)
  new THREE.Vector3(3.48,  2.52, -2.35),  // 03 CAPTAIN -> JUDGE
  new THREE.Vector3(3.55,  0.52,  0.62)   // 04 06:00 DOSSIER (just off upper-right of dossier, keeping READY 100% clear!)
];

// ---------- 10. CAMERA CHOREOGRAPHY (20s LOOP + DEDICATED WIDE & PHONE HERO STILLS) ----------
const LOOP_DURATION = 20.0;

// Wide 16:9 hero still framing: shows overhead work lamp, full vote board below masthead, Captain/Judge, & dawn dossier!
const WIDE_HERO_CAM = {
  pos: new THREE.Vector3(-0.85, 5.45, 11.45),
  target: new THREE.Vector3(0.25, 0.85, -0.45),
  fov: 35
};

// Phone 4:5 portrait hero still framing: table fills width cleanly, centered vertically between masthead and 2x2 cards!
const PHONE_HERO_CAM = {
  pos: new THREE.Vector3(-0.65, 6.75, 13.45),
  target: new THREE.Vector3(0.15, 0.55, -0.45),
  fov: 40
};

const camKeyframes = [
  { t: 0.0,  pos: [-0.85, 5.45, 11.45], target: [ 0.25, 0.85, -0.45] },
  { t: 2.5,  pos: [-3.95, 3.35,  5.35], target: [-1.15, 0.25,  0.35] },
  { t: 5.0,  pos: [-2.55, 2.90,  4.45], target: [-0.95, 0.65, -0.55] },
  { t: 7.5,  pos: [-2.15, 2.75,  2.85], target: [-1.35, 1.85, -2.85] },
  { t: 10.0, pos: [-0.15, 3.05,  3.45], target: [-0.55, 1.75, -2.55] },
  { t: 12.5, pos: [ 1.15, 3.35,  3.65], target: [ 2.75, 1.35, -1.95] },
  { t: 15.0, pos: [ 3.75, 3.05,  4.25], target: [ 2.55, 0.95, -0.85] },
  { t: 17.5, pos: [ 3.15, 3.05,  5.35], target: [ 2.15, 0.30,  1.15] },
  { t: 20.0, pos: [-0.85, 5.45, 11.45], target: [ 0.25, 0.85, -0.45] }
];

function smoothstep(a, b, x) {
  const t = Math.max(0, Math.min(1, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
}

function sampleCamera(t) {
  const wrapped = ((t % LOOP_DURATION) + LOOP_DURATION) % LOOP_DURATION;
  let k0 = camKeyframes[0], k1 = camKeyframes[1];
  for (let i = 0; i < camKeyframes.length - 1; i++) {
    if (wrapped >= camKeyframes[i].t && wrapped <= camKeyframes[i + 1].t) {
      k0 = camKeyframes[i]; k1 = camKeyframes[i + 1];
      break;
    }
  }
  const f = smoothstep(k0.t, k1.t, wrapped);
  const pos = new THREE.Vector3(
    THREE.MathUtils.lerp(k0.pos[0], k1.pos[0], f),
    THREE.MathUtils.lerp(k0.pos[1], k1.pos[1], f),
    THREE.MathUtils.lerp(k0.pos[2], k1.pos[2], f)
  );
  const target = new THREE.Vector3(
    THREE.MathUtils.lerp(k0.target[0], k1.target[0], f),
    THREE.MathUtils.lerp(k0.target[1], k1.target[1], f),
    THREE.MathUtils.lerp(k0.target[2], k1.target[2], f)
  );
  if (window.innerHeight > window.innerWidth) {
    const dir = pos.clone().sub(target).multiplyScalar(1.25);
    pos.copy(target).add(dir);
  }
  return { pos, target };
}

// ---------- 11. ANIMATION STATE MACHINE ----------
const clockReadout = document.getElementById('clockReadout');
const phaseTag = document.getElementById('phaseTag');
const shiftMeter = document.getElementById('shiftMeter');

function updateSceneAtTime(t, heroLock = false) {
  const time = ((t % LOOP_DURATION) + LOOP_DURATION) % LOOP_DURATION;
  const act = heroLock ? 3 : Math.min(3, Math.floor(time / 5.0));

  const totalMins = heroLock ? 360 : Math.floor(120 + (time / LOOP_DURATION) * 240);
  const hh = String(Math.floor(totalMins / 60)).padStart(2, '0');
  const mm = String(totalMins % 60).padStart(2, '0');
  if (clockReadout) clockReadout.textContent = `${hh}:${mm}`;
  const nt = document.getElementById('narratorText');
  if (nt) {
    const lines = [
      ['NOW · 02:00','The league is asleep. The crew clocks in and starts sorting bids, trades and rookie cards.'],
      ['NOW · 03:00','A close call. The crew votes. Clear majority? Settled. Split vote? Kicked upstairs.'],
      ['NOW · 04:00','The captain checks the crew. The judge makes the final call on anything still in doubt.'],
      ['NOW · 06:00','Dossier stamped READY: offseason sims run, orphan teams handled, every move explained.']];
    const L = lines[act];
    if (nt.dataset.act !== String(act)) { nt.dataset.act = String(act); nt.textContent = L[1]; nt.previousElementSibling.textContent = L[0]; }
  }
  if (phaseTag) {
    const labels = ['CREW ACTIVE', 'SPLIT VOTE', 'JUDGE CALL', 'DOSSIER READY'];
    phaseTag.textContent = labels[act];
    phaseTag.classList.toggle('ready', act === 3);
  }
  if (shiftMeter) {
    [...shiftMeter.children].forEach((bar, i) => {
      bar.className = i < act ? 'on' : i === act ? 'now' : '';
    });
  }

  cardEls.forEach((el, i) => el.classList.toggle('active', !heroLock && i === act));
  pinEls.forEach((el, i) => el.classList.toggle('active', !heroLock && i === act));

  const voteRaise = heroLock ? 0.85 : smoothstep(4.6, 5.6, time) * (1 - smoothstep(10.0, 11.2, time));
  crewUnits.forEach(u => {
    const a = time * u.speed + u.phase;
    const nx = u.cx + Math.sin(a) * u.mx;
    const nz = u.cz + Math.cos(a * 0.85) * u.mz;
    const vx = Math.cos(a) * u.mx * u.speed;
    const vz = -Math.sin(a * 0.85) * u.mz * u.speed * 0.85;
    u.group.position.x = nx;
    u.group.position.z = nz;
    u.group.rotation.y = Math.atan2(vx, vz);
    u.flagPivot.rotation.z = THREE.MathUtils.lerp(Math.PI * 0.48, 0.0, voteRaise);
  });

  movableCards.forEach(mc => {
    mc.mesh.position.x = mc.baseX + Math.sin(time * 0.6 + mc.phase) * 0.08;
    mc.mesh.position.z = mc.baseZ + Math.cos(time * 0.5 + mc.phase) * 0.06;
    mc.mesh.rotation.y = mc.baseRy + Math.sin(time * 0.4 + mc.phase) * 0.05;
  });

  animatedFlaps.forEach(f => {
    if (heroLock) {
      f.pivot.visible = false;
      f.rowPlate.material.map = f.finalTex;
      return;
    }
    const flipStart = 5.4 + f.idx * 0.72;
    const flipEnd = flipStart + 0.55;
    if (time < flipStart) {
      f.pivot.visible = false;
      f.rowPlate.material.map = f.altTex;
    } else if (time <= flipEnd) {
      const p = (time - flipStart) / (flipEnd - flipStart);
      f.pivot.visible = true;
      f.pivot.rotation.x = p * Math.PI;
      f.rowPlate.material.map = p > 0.5 ? f.finalTex : f.altTex;
    } else {
      f.pivot.visible = false;
      f.rowPlate.material.map = f.finalTex;
    }
  });

  // two phases, never inside the desk: rise straight up beside it, then slide across its top
  const rise = heroLock ? 1 : smoothstep(9.8, 11.4, time) * (1 - smoothstep(19.2, 19.9, time));
  const slide = heroLock ? 1 : smoothstep(11.5, 12.4, time) * (1 - smoothstep(18.6, 19.2, time));
  const liftProgress = heroLock ? 1 : Math.max(rise * 0.6, slide);
  liftCarrier.position.set(
    THREE.MathUtils.lerp(-1.98, -0.92, slide),
    THREE.MathUtils.lerp(0.22, 1.215, rise) - 0.07 * slide,
    0
  );
  captainUnit.rotation.y = THREE.MathUtils.lerp(-0.2, -0.75, liftProgress);

  let gavelAngle = -0.58;
  if (!heroLock && time >= 12.8 && time <= 14.6) {
    const down = smoothstep(13.0, 13.35, time);
    const up = smoothstep(13.8, 14.4, time);
    gavelAngle = THREE.MathUtils.lerp(-0.62, 0.02, down * (1 - up));
  } else if (heroLock) {
    gavelAngle = -0.22;
  }
  gavelPivot.rotation.z = gavelAngle;

  const dawnAmount = heroLock ? 1.0 : smoothstep(14.5, 17.5, time) * (1 - smoothstep(19.3, 20.0, time));
  dawnSun.intensity = THREE.MathUtils.lerp(0.0, 4.6, dawnAmount);
  winBackMat.color.set('#1b2029').lerp(new THREE.Color('#f4b968'), dawnAmount);
  workSpot.intensity = THREE.MathUtils.lerp(58, 44, dawnAmount);

  const stampHit = heroLock ? 1.0 : smoothstep(15.2, 16.0, time);
  const stampRetract = heroLock ? 1.0 : smoothstep(16.3, 17.1, time);
  const stamped = heroLock || time >= 15.85;
  dossierCoverMat.map = stamped ? dossierTexStamped : dossierTexUnstamped;

  if (!heroLock && time >= 14.8 && time <= 17.4) {
    const arc = Math.sin(stampHit * Math.PI);
    const toTarget = smoothstep(14.8, 15.65, time) * (1 - stampRetract);
    stampGroup.position.set(
      THREE.MathUtils.lerp(1.18, 0.24, toTarget),
      THREE.MathUtils.lerp(0.0, 0.16, toTarget) + arc * 0.42 * (1 - smoothstep(15.6, 15.9, time)),
      THREE.MathUtils.lerp(0.56, 0.34, toTarget)
    );
  } else {
    stampGroup.position.set(1.18, 0.0, 0.56);
  }
}

const projVec = new THREE.Vector3();
function updatePins() {
  const w = window.innerWidth, h = window.innerHeight;
  pinAnchors.forEach((anchor, i) => {
    projVec.copy(anchor).project(camera);
    const visible = projVec.z < 1 && projVec.x > -1.05 && projVec.x < 1.05 && projVec.y > -1.05 && projVec.y < 1.05;
    const el = pinEls[i];
    if (!visible) {
      el.style.opacity = '0';
      return;
    }
    el.style.opacity = '1';
    const sx = (projVec.x * 0.5 + 0.5) * w;
    const sy = (-projVec.y * 0.5 + 0.5) * h;
    el.style.left = sx.toFixed(1) + 'px';
    el.style.top = sy.toFixed(1) + 'px';
  });
}

// ---------- 12. INTERACTIVE CONTROLS & ORBIT DRAG ----------
let isPlaying = !exportMode;
let heroStillMode = Boolean(exportMode);
let simTime = exportMode ? 17.8 : 0.0;
let lastReal = performance.now();

let userYaw = 0, userPitch = 0, dragging = false, lastX = 0, lastY = 0;

if (!exportMode) {
  canvas.addEventListener('pointerdown', e => {
    dragging = true; lastX = e.clientX; lastY = e.clientY;
  });
  window.addEventListener('pointermove', e => {
    if (!dragging) return;
    userYaw = THREE.MathUtils.clamp(userYaw - (e.clientX - lastX) * 0.005, -0.75, 0.75);
    userPitch = THREE.MathUtils.clamp(userPitch + (e.clientY - lastY) * 0.003, -0.22, 0.35);
    lastX = e.clientX; lastY = e.clientY;
  });
  window.addEventListener('pointerup', () => { dragging = false; });

  const btnPlay = document.getElementById('btnPlay');
  const btnHero = document.getElementById('btnHero');
  btnPlay.addEventListener('click', () => {
    heroStillMode = false;
    btnHero.classList.remove('on');
    isPlaying = !isPlaying;
    btnPlay.textContent = isPlaying ? 'PAUSE' : 'PLAY';
    btnPlay.classList.toggle('on', isPlaying);
  });
  btnHero.addEventListener('click', () => {
    heroStillMode = !heroStillMode;
    btnHero.classList.toggle('on', heroStillMode);
    if (heroStillMode) {
      isPlaying = false; btnPlay.textContent = 'PLAY'; btnPlay.classList.remove('on');
      userYaw = 0; userPitch = 0;
    }
  });
  document.querySelectorAll('[data-act]').forEach(btn => {
    btn.addEventListener('click', () => {
      const act = Number(btn.dataset.act);
      heroStillMode = false;
      btnHero.classList.remove('on');
      simTime = act * 5.0 + 2.5;
      userYaw = 0; userPitch = 0;
    });
  });
}

function applyCamera(pos, target, fov) {
  if (camera.fov !== fov) {
    camera.fov = fov;
    camera.updateProjectionMatrix();
  }
  const offset = pos.clone().sub(target);
  if (userYaw !== 0 || userPitch !== 0) {
    const sph = new THREE.Spherical().setFromVector3(offset);
    sph.theta += userYaw;
    sph.phi = THREE.MathUtils.clamp(sph.phi + userPitch, 0.45, 1.38);
    offset.setFromSpherical(sph);
  }
  camera.position.copy(target).add(offset);
  camera.lookAt(target);
}

function renderFrame(now) {
  const dt = Math.min(0.05, (now - lastReal) / 1000);
  lastReal = now;

  if (isPlaying && !heroStillMode) {
    simTime = (simTime + dt) % LOOP_DURATION;
  }

  updateSceneAtTime(simTime, heroStillMode);

  if (heroStillMode) {
    const cfg = (exportMode === 'phone' || (!exportMode && window.innerHeight > window.innerWidth))
      ? PHONE_HERO_CAM
      : WIDE_HERO_CAM;
    applyCamera(cfg.pos, cfg.target, cfg.fov);
  } else {
    const { pos, target } = sampleCamera(simTime);
    applyCamera(pos, target, 35);
  }

  renderer.render(scene, camera);
  updatePins();

  if (!exportMode) {
    requestAnimationFrame(renderFrame);
  } else {
    document.documentElement.dataset.renderReady = '1';
  }
}

window.addEventListener('resize', () => {
  if (exportMode) return;
  camera.aspect = window.innerWidth / window.innerHeight;
  camera.updateProjectionMatrix();
  renderer.setSize(window.innerWidth, window.innerHeight);
  document.body.classList.toggle('layout-phone', window.innerHeight > window.innerWidth);
});

lastReal = performance.now();
renderFrame(lastReal);
