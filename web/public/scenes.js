// Pictures behind the pages of the themes that have one (seasons, hearts, gears). Loaded by theme.js only when
// such a theme is on. Drawn here as SVG, no picture files.
//
// A scene is made of layers, back to front, so that each can move by itself later:
//   stars   dots over the whole page          light   the sun or the moon
//   clouds  each cloud is a group .cloud       ground  hills, trees, sea; things that could move are groups with a class
//   fall    petals, leaves, snow: single elements placed in % of the page
// light, clouds and ground share one drawing area: 1280 wide, y from 480 (top) to 720 (bottom of the page).
(() => {
  'use strict';

  // The same "random" places on every load.
  let seed = 1;
  const rnd = (a, b) => {
    seed = (seed * 16807) % 2147483647;
    return a + ((b - a) * seed) / 2147483647;
  };
  const times = (n, f) => Array.from({ length: n }, (_, i) => f(i)).join('');
  const r1 = (v) => Math.round(v * 10) / 10;

  const dot = (x, y, r, fill, o = 1) => `<circle cx="${x}" cy="${y}" r="${r}" fill="${fill}" opacity="${o}"/>`;
  const oval = (x, y, rx, ry, fill, more = '') => `<ellipse cx="${x}" cy="${y}" rx="${rx}" ry="${ry}" fill="${fill}" ${more}/>`;
  const shape = (d, fill, o = 1) => `<path d="${d}" fill="${fill}" opacity="${o}"/>`;
  const line = (d, stroke, w, o = 1) =>
    `<path d="${d}" fill="none" stroke="${stroke}" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round" opacity="${o}"/>`;
  // Two groups: the outer one holds the place, the inner one (with the class) is free to move.
  const put = (x, y, s, what, cls = '', turn = 0) =>
    `<g transform="translate(${r1(x)} ${r1(y)}) scale(${s}) rotate(${turn})"><g${cls ? ` class="${cls}"` : ''}>${what}</g></g>`;

  // --- things ---
  const heart = (f) => shape('M0 9C-14-1-10-11-4-11-1-11 0-8 0-7 0-8 1-11 4-11 10-11 14-1 0 9Z', f);
  const petal = (f) => shape('M0-7C6-4 6 4 0 7-5 3-5-4 0-7Z', f);
  const leaf = (f, vein) => shape('M0-12C9-6 9 5 0 12-9 5-9-6 0-12Z', f) + line('M0-10V17', vein, 1.4);
  const maple = (f) => shape('M0-14 4-7 9-9 8-2 14-1 8 5 9 9 1 7 1 15-1 15-1 7-9 9-8 5-14-1-8-2-9-9-4-7Z', f);
  const flake = (c) =>
    [0, 60, 120].map((a) => `<g transform="rotate(${a})">${line('M0-11V11M-3.5-9 0-5.5 3.5-9M-3.5 9 0 5.5 3.5 9', c, 1.5)}</g>`).join('');
  const tulip = (f, green) =>
    line('M0 0V30', green, 3) +
    shape('M0 26C-12 22-13 12-12 8-6 12-1 18 0 26ZM0 26C10 22 12 14 11 11 6 14 1 19 0 26Z', green) +
    shape('M-9-14-4-8 0-17 4-8 9-14C11-2 7 3 0 3-7 3-11-2-9-14Z', f);
  const tree = (trunk, c) =>
    shape('M-5 0-3-50H3L5 0Z', trunk) + dot(-18, -58, 22, c[0]) + dot(18, -60, 22, c[1]) + dot(0, -80, 26, c[2]) + dot(2, -54, 18, c[0]);
  const fir = (green, snow) =>
    shape('M-4 0V-14H4V0Z', '#6b4630') +
    [[0, 30], [-24, 25], [-46, 19]]
      .map(
        ([y, w]) =>
          shape(`M${-w} ${y - 10}Q0 ${y - 2} ${w} ${y - 10}L0 ${y - 50}Z`, green) +
          shape(`M0 ${y - 50}L${w * 0.42} ${y - 33}Q${w * 0.2} ${y - 29} 0 ${y - 34} ${-w * 0.2} ${y - 29} ${-w * 0.42} ${y - 33}Z`, snow),
      )
      .join('');
  const pumpkin = (f, dark) =>
    shape('M-3-34C-4-42 2-46 6-46L8-42C4-41 3-38 4-34Z', '#4d7a2e') + oval(-14, -16, 16, 18, dark) + oval(14, -16, 16, 18, dark) + oval(0, -16, 12, 19, f);
  const snowman = (white, scarf) =>
    dot(0, -18, 20, white) + dot(0, -47, 14, white) + shape('M-11-58H11V-61H7V-74H-7V-61H-11Z', '#26364d') + shape('M0-47 14-44 0-43Z', '#f08a3c') +
    dot(-5, -51, 1.7, '#26364d') + dot(5, -51, 1.7, '#26364d') + shape('M-13-37Q0-31 13-37L12-32Q0-27-12-32ZM6-32 11-18 5-17 2-31Z', scarf);
  const gear = (f, hole) =>
    times(8, (i) => `<rect x="-5" y="-30" width="10" height="14" rx="2" fill="${f}" transform="rotate(${i * 45})"/>`) + dot(0, 0, 23, f) + dot(0, 0, 9, hole);
  const car = (f, tyre, glass) =>
    shape('M-44-8C-44-20-36-22-28-23L-16-38H14L28-23C40-22 45-18 45-8Z', f) + shape('M-22-24-13-34H-3V-24ZM2-24V-34H12L21-24Z', glass) +
    [-25, 26].map((x) => dot(x, -7, 10, tyre) + dot(x, -7, 4.5, glass)).join('') + dot(42, -15, 3, '#ffd766');
  const boat = (hull, sail, jib) => shape('M-30 0H34L24 14H-20Z', hull) + shape('M0-4V-62L30-4Z', sail) + shape('M-4-4V-50L-24-4Z', jib);
  const parasol = (pole) =>
    line('M0 0V-62', pole, 4) + shape('M-46-56C-40-92 40-92 46-56Q34-64 23-56 11-64 0-56-11-64-23-56-34-64-46-56Z', '#ef5a4c') +
    shape('M-23-56C-20-78-8-83 0-83 8-83 20-78 23-56 11-64 0-56-11-64-23-56Z', '#fff');
  const palm = (trunk, green) =>
    line('M0 0C-4-40 6-70 14-92', trunk, 8) +
    [-150, -105, -60, -15, 30].map((a) => `<g transform="translate(14 -92) rotate(${a})">${shape('M0 0C14-14 36-12 48 8 32 0 16 2 0 0Z', green)}</g>`).join('');

  // --- landscape ---
  const hill = (y, a, f) => shape(`M0 ${y}C200 ${y - a} 380 ${y + a * 0.6} 640 ${y - a * 0.3}S1080 ${y - a} 1280 ${y + a * 0.2}V724H0Z`, f);
  const cloud = (x, y, s, f) => put(x, y, s, shape('M-40 10C-56 10-54-10-38-9-34-28-8-28-3-14 8-24 28-18 28-6 46-8 46 10 34 10Z', f), 'cloud');
  const sun = (x, y, r, f, rays) =>
    put(x, y, 1, dot(0, 0, r, f) + (rays ? times(12, (i) => `<g transform="rotate(${i * 30})">${line(`M0 ${-r - 12}V${-r - 28}`, f, 5)}</g>`) : ''), 'sun');
  const crescent = (x, y, f) => put(x, y, 1, shape('M6-26A27 27 0 1 0 26 8 21 21 0 1 1 6-26Z', f), 'moon');
  const fullMoon = (x, y, f) => put(x, y, 1, dot(0, 0, 30, f), 'moon');

  const falling = (n, f) => ({ n, f });
  const firs = (green, snow) => [[70, 690, 1.2], [150, 700, 0.9], [940, 686, 1], [1130, 694, 1.4], [1220, 702, 1]].map(([x, y, s]) => put(x, y, s, fir(green, snow))).join('');

  // --- scenes: night = false or true ---
  const scenes = {
    spring: (night) => ({
      stars: night ? 45 : 0,
      light: night ? crescent(1130, 535, '#f7e9c8') : '',
      clouds: night ? '' : cloud(1040, 535, 1.2, '#fff') + cloud(300, 520, 0.9, '#fff'),
      ground:
        hill(620, 40, night ? '#33405a' : '#c9e5b3') + hill(658, 28, night ? '#27354a' : '#9fd08a') +
        [[120, 668, 1.15], [1010, 664, 1.3], [1200, 672, 0.95]]
          .map(([x, y, s]) => put(x, y, s, tree(night ? '#5b4257' : '#8a5a44', night ? ['#b56a94', '#9c5684', '#c97fa7'] : ['#f7b7cf', '#f39dbf', '#fbcddd']), 'tree'))
          .join('') +
        times(17, (i) =>
          put(210 + i * 44 + rnd(-8, 8), 680 + rnd(-6, 8), r1(rnd(0.8, 1)), tulip(['#e84a7f', '#ffc93c', '#a56be0'][i % 3], night ? '#3d7060' : '#4c9a4a'), 'flower'),
        ),
      fall: falling(20, () => petal(night ? '#d987ad' : '#f08fb4')),
    }),
    summer: (night) => ({
      stars: night ? 70 : 0,
      light: night
        ? fullMoon(1090, 556, '#ffe9b0') + times(5, (i) => `<rect x="${1068 + i * 3}" y="${618 + i * 8}" width="${46 - i * 6}" height="3" rx="1.5" fill="#ffe9b0" opacity=".6"/>`)
        : sun(1080, 556, 42, '#ffd23f', true),
      clouds: night ? '' : cloud(250, 530, 1.1, '#fff') + cloud(700, 512, 0.8, '#fff'),
      ground:
        shape('M0 612H1280V724H0Z', night ? '#1f5c86' : '#4fc0dc') +
        put(760, 624, 1.1, night ? boat('#a83c2b', '#c9d3dd', '#c2ae86') : boat('#d9482b', '#fff', '#ffe1a0'), 'boat') +
        `<g class="wave">${shape(`M-80 640${times(18, () => 'q20-12 40 0t40 0')}V724H-80Z`, night ? '#174a70' : '#2ea6c9')}</g>` +
        shape('M0 672C260 640 420 706 700 690S1100 676 1280 700V724H0Z', night ? '#5d5146' : '#f7dc9c') +
        put(170, 690, 1.25, parasol(night ? '#5e4634' : '#8a5a34')) + put(1190, 712, 1.2, palm(night ? '#5e4634' : '#9b6b3f', night ? '#2f7258' : '#3fa34d'), 'tree') +
        (night ? times(14, () => `<circle class="firefly" cx="${r1(rnd(260, 1100))}" cy="${r1(rnd(520, 680))}" r="2.4" fill="#ffe27a"/>`) : ''),
      fall: null,
    }),
    autumn: (night) => {
      const c = night ? ['#b4541c', '#8f3420', '#c98427'] : ['#e2701c', '#cf4520', '#f0a52a'];
      return {
        stars: night ? 40 : 0,
        light: night ? crescent(1070, 535, '#ffdfa8') : sun(1070, 552, 32, '#fff1c9', false),
        clouds: night ? '' : cloud(360, 528, 1, '#fff6e2'),
        ground:
          hill(618, 38, night ? '#5a3020' : '#e6b56a') + hill(660, 26, night ? '#40231a' : '#c98a45') +
          [[90, 672, 1.2, 0], [240, 676, 0.9, 1], [950, 668, 1.05, 2], [1170, 676, 1.35, 0]]
            .map(([x, y, s, k]) => put(x, y, s, tree(night ? '#4a2c1e' : '#6d4327', [c[k], c[(k + 1) % 3], c[(k + 2) % 3]]), 'tree'))
            .join('') +
          put(560, 692, 0.9, night ? pumpkin('#b9621b', '#944a13') : pumpkin('#f08a24', '#d96f14')) +
          put(618, 698, 0.65, night ? pumpkin('#b9621b', '#944a13') : pumpkin('#f08a24', '#d96f14')),
        fall: falling(24, (i) => (i % 2 ? maple(c[i % 3]) : leaf(c[i % 3], night ? '#5d2a12' : '#8a3a10'))),
      };
    },
    winter: (night) => ({
      stars: night ? 70 : 0,
      light: night ? crescent(1040, 520, '#f1f6ff') : sun(1040, 540, 28, '#fff0c0', false),
      clouds: '',
      ground:
        shape('M0 640 170 545 290 610 430 530 600 640 760 560 930 640 1100 580 1280 650V724H0Z', night ? '#24426e' : '#c0d5ea') +
        shape('M170 545 210 566 180 572 160 566 128 568ZM430 530 474 562 440 560 420 568 382 556ZM760 560 806 582 770 580 720 580Z', night ? '#6d8ab5' : '#fff') +
        hill(664, 22, night ? '#3a5a88' : '#fff') + firs(night ? '#1b4f50' : '#2f7465', night ? '#a9c1e0' : '#fff') +
        put(640, 702, 0.95, snowman(night ? '#c3d5ec' : '#e6eff9', '#d63d3d')),
      fall: falling(28, () => flake(night ? '#cfe6ff' : '#7fb0db')),
    }),
    hearts: (night) => {
      const c = night ? ['#c4487a', '#8f2f5a', '#ff7aad'] : ['#f0709e', '#f79bbb', '#e23f7b'];
      return {
        stars: night ? 35 : 0,
        light: '',
        clouds: cloud(260, 550, 1.3, night ? '#55203b' : '#fff') + cloud(1020, 530, 1.5, night ? '#55203b' : '#fff'),
        ground:
          hill(640, 36, night ? '#6a2145' : '#ffb7cf') + hill(672, 24, night ? '#541a37' : '#ff9abd') +
          [[150, 640, 3.4, -12], [230, 664, 2.2, 14], [1080, 636, 3.8, 10], [1170, 664, 2.4, -14], [640, 672, 2.2, 0]]
            .map(([x, y, s, turn], i) => line(`M${x} ${y}V${y + 80}`, night ? '#8f3560' : '#e0688f', 2) + put(x, y, s, heart(c[i % 3]) + line('M-7-4C-8-7-6-9-4-9', '#fff', 1.6, 0.7), 'balloon', turn))
            .join(''),
        fall: falling(24, (i) => heart(c[i % 3])),
      };
    },
    gears: (night) => {
      const c = night ? ['#2d5f94', '#24507f', '#3c76b0'] : ['#7fb0e0', '#5b95d1', '#a3c6ea'];
      return {
        stars: night ? 35 : 0,
        light: '',
        clouds: '',
        ground:
          [[90, 610, 2.6, 8], [182, 662, 1.5, 20], [1190, 600, 3, 4], [1078, 654, 1.7, 14], [640, 640, 1.5, 10], [704, 612, 1.05, 30]]
            .map(([x, y, s, turn], i) => put(x, y, s, gear(c[i % 3], night ? '#163353' : '#cbe1f7'), i % 2 ? 'gear back' : 'gear', turn))
            .join('') +
          shape('M0 676H1280V724H0Z', night ? '#22364d' : '#6f8398') +
          times(22, (i) => `<rect x="${i * 60 + 10}" y="697" width="30" height="3.5" fill="#fff" opacity=".75"/>`) +
          put(300, 692, 1.15, car('#e5484d', '#22303f', '#dff0ff'), 'car') + put(520, 692, 1.05, car('#f5b301', '#22303f', '#dff0ff'), 'car') +
          put(870, 692, 1.2, car(night ? '#5cb2ff' : '#1660b8', '#22303f', '#dff0ff'), 'car'),
        fall: falling(14, (i) => `<g transform="scale(.42)">${gear(c[i % 3], night ? '#12283f' : '#d0e4f8')}</g>`),
      };
    },
  };

  const layer = (cls, what) => (what ? `<svg class="${cls}" viewBox="0 480 1280 240" aria-hidden="true">${what}</svg>` : '');

  /** The markup of a scene. small = for a preview: no stars and nothing falling. */
  function draw(name, night, small) {
    seed = 4242;
    const s = scenes[name](night);
    let out = '';
    if (!small) out += times(s.stars, () => `<i class="star" style="left:${r1(rnd(0, 100))}%;top:${r1(rnd(4, 78))}%;opacity:${r1(rnd(0.3, 0.9))}"></i>`);
    out += layer('light', s.light) + layer('clouds', s.clouds) + layer('ground', s.ground);
    if (!small && s.fall) {
      out += times(s.fall.n, (i) => {
        const place = `left:${r1(rnd(0, 98))}%;top:${r1(rnd(8, 80))}%;width:${Math.round(rnd(16, 32))}px;opacity:${r1(rnd(0.5, 0.95))}`;
        return `<i class="fall" style="${place}"><svg viewBox="-17 -17 34 34" aria-hidden="true"><g transform="rotate(${Math.round(rnd(0, 360))})">${s.fall.f(i)}</g></svg></i>`;
      });
    }
    return out;
  }

  window.farmScenes = { draw };
})();
