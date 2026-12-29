import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { walkFiles, webuiDir } from './helpers/test-env.mjs';

function parseCssDefinedClasses(cssText) {
  const stripped = cssText.replace(/\/\*[\s\S]*?\*\//g, '');
  const defined = new Set();
  const stack = [];
  let buf = '';
  for (let i = 0; i < stripped.length; i++) {
    const ch = stripped[i];
    if (ch === '{') {
      const head = buf.trim();
      const isAt = head.startsWith('@');
      if (!isAt) {
        for (const m of head.matchAll(/\.([a-zA-Z_-][a-zA-Z0-9_-]*)/g)) defined.add(m[1]);
      }
      stack.push(isAt ? 'at' : 'rule');
      buf = '';
    } else if (ch === '}') {
      stack.pop();
      buf = '';
    } else if (ch === ';' && stack[stack.length - 1] !== 'rule') {
      buf = '';
    } else if (stack[stack.length - 1] !== 'rule') {
      buf += ch;
    }
  }
  return defined;
}

function extractOutcomeClassTokens(expr) {
  const tokens = [];
  const cleaned = expr
    .replace(/[!=]==?\s*['"][^'"]*['"]/g, ' ')
    .replace(/\.\w+\(\s*['"][^'"]*['"]\s*\)/g, ' ');
  for (const m of cleaned.matchAll(/(?:^|[?:&|(])\s*['"]([^'"]*)['"]/g)) {
    for (const tok of m[1].trim().split(/\s+/)) {
      if (tok) tokens.push(tok);
    }
  }
  return tokens;
}

function collectStaticTsxClasses(tsxFiles) {
  const used = new Map();
  const record = (tok, relFile) => {
    if (!tok) return;
    if (!used.has(tok)) used.set(tok, new Set());
    used.get(tok).add(relFile);
  };
  for (const f of tsxFiles) {
    const txt = fs.readFileSync(f, 'utf8');
    const rel = path.relative(path.join(webuiDir, 'src'), f);
    for (const m of txt.matchAll(/\b(?:class|className)\s*=\s*["']([^"']+)["']/g)) {
      for (const tok of m[1].trim().split(/\s+/)) record(tok, rel);
    }
    for (const m of txt.matchAll(/\b(?:class|className)\s*=\s*\{\s*`([^`]*)`\s*\}/g)) {
      const raw = m[1];
      for (const tok of raw
        .replace(/\$\{[^}]*\}/g, ' ')
        .trim()
        .split(/\s+/))
        record(tok, rel);
      for (const expr of raw.matchAll(/\$\{([^}]*)\}/g)) {
        for (const tok of extractOutcomeClassTokens(expr[1])) record(tok, rel);
      }
    }
    for (const m of txt.matchAll(/\b(?:class|className)\s*=\s*\{([^{}`]+)\}/g)) {
      for (const tok of extractOutcomeClassTokens(m[1])) record(tok, rel);
    }
  }
  return used;
}

test('Static safety guards: zero dangerouslySetInnerHTML, zero class="seg", explicit button types, neutral companion title', () => {
  const srcFiles = walkFiles(path.join(webuiDir, 'src'), /\.(ts|tsx|css)$/);
  assert.ok(srcFiles.length > 0);
  for (const f of srcFiles) {
    const txt = fs.readFileSync(f, 'utf8');
    assert.equal(txt.includes('dangerouslySetInnerHTML'), false, `Forbidden dangerouslySetInnerHTML in ${f}`);
    assert.equal(txt.includes('写只保护'), false, `Typo 写只保护 in ${f}`);
    if (/\.(ts|tsx)$/.test(f)) {
      assert.equal(
        /class\s*=\s*["']seg(?:\s|["'])/.test(txt),
        false,
        `Forbidden undefined class="seg" in ${f}`,
      );
      for (const m of txt.matchAll(/<button\b([^>]*)>/g)) {
        assert.match(m[1], /\btype\s*=/, `Missing explicit type attribute on <button> in ${f}`);
      }
    }
  }

  const compHtml = fs.readFileSync(path.join(webuiDir, 'companion.html'), 'utf8');
  assert.match(compHtml, /<title>mpvhub Companion<\/title>/);
});

function loadSharedCssBundle() {
  const sharedDir = path.join(webuiDir, 'src', 'shared');
  const cssFiles = walkFiles(sharedDir, /\.css$/).sort();
  assert.ok(cssFiles.length >= 4, `Expected modular CSS files under src/shared, found ${cssFiles.length}`);
  const byRel = new Map(
    cssFiles.map((f) => [path.relative(sharedDir, f).replace(/\\/g, '/'), fs.readFileSync(f, 'utf8')]),
  );
  return {
    files: cssFiles,
    byRel,
    combined: [...byRel.values()].join('\n\n'),
  };
}

test('Static TSX-to-CSS guard: every static class/className token in src/**/*.tsx is defined across src/shared/**/*.css', () => {
  const { byRel } = loadSharedCssBundle();
  const defined = new Set();
  for (const content of byRel.values()) {
    for (const cls of parseCssDefinedClasses(content)) defined.add(cls);
  }
  const tsxFiles = walkFiles(path.join(webuiDir, 'src'), /\.tsx$/);
  const used = collectStaticTsxClasses(tsxFiles);
  assert.ok(used.size >= 30, `Expected >= 30 static TSX CSS classes, found ${used.size}`);

  const missing = [];
  for (const [tok, files] of [...used.entries()].sort()) {
    if (!defined.has(tok)) {
      missing.push(`${tok} (${[...files].join(', ')})`);
    }
  }
  assert.deepEqual(missing, [], `Undefined CSS classes referenced in TSX: ${missing.join('; ')}`);

  // Companion isolation guard: styles.css must NOT import admin.css, and every class used by Companion
  // (plus Companion-imported shared views) must be defined outside styles/admin.css.
  const barrel = byRel.get('styles.css') || '';
  assert.equal(barrel.includes('admin.css'), false, 'styles.css must NOT import admin.css');
  const compDefined = new Set();
  for (const [rel, content] of byRel.entries()) {
    if (rel === 'styles/admin.css') continue;
    for (const cls of parseCssDefinedClasses(content)) compDefined.add(cls);
  }
  const compTsxFiles = [
    ...walkFiles(path.join(webuiDir, 'src', 'companion'), /\.tsx$/),
    path.join(webuiDir, 'src', 'shared', 'RichTextView.tsx'),
    path.join(webuiDir, 'src', 'shared', 'theme.tsx'),
  ];
  const compUsed = collectStaticTsxClasses(compTsxFiles);
  const compMissing = [];
  for (const [tok, files] of [...compUsed.entries()].sort()) {
    if (!compDefined.has(tok)) {
      compMissing.push(`${tok} (${[...files].join(', ')})`);
    }
  }
  assert.deepEqual(
    compMissing,
    [],
    `Companion TSX references CSS classes missing from non-admin shared CSS: ${compMissing.join('; ')}`,
  );
});

test('WCAG 2.1 AA contrast >= 4.5:1 across light and dark tokens plus sticky modal footer & primary muted rule', () => {
  const { combined: css } = loadSharedCssBundle();
  assert.match(
    css,
    /button\.primary\s+\.muted\s*\{\s*color\s*:\s*var\(--accent-text\)\s*;\s*\}/,
    'Expected button.primary .muted rule using var(--accent-text)',
  );
  assert.match(
    css,
    /\.modal-footer-sticky\s*\{[\s\S]*?position\s*:\s*sticky;[\s\S]*?bottom\s*:\s*0;/,
    'Expected sticky modal footer rule',
  );
  assert.match(
    css,
    /\.nav-item\.active\s+\.badge\.ok[\s\S]*?\{\s*background\s*:\s*var\(--panel\)\s*;\s*\}/,
    'Expected .nav-item.active .badge.ok rule using var(--panel)',
  );
  assert.match(
    css,
    /button\.spoiler\s*>\s*span\s*\{[\s\S]*?visibility\s*:\s*hidden;[\s\S]*?opacity\s*:\s*0;/,
    'Expected unrevealed spoiler span to hide visually and from axe-core visibleVirtual',
  );
  assert.match(
    css,
    /button\.spoiler\.revealed\s*>\s*span\s*\{[\s\S]*?visibility\s*:\s*visible;[\s\S]*?opacity\s*:\s*1;/,
    'Expected revealed spoiler span to restore visibility and opacity',
  );

  const parseBlock = (re) => {
    const m = css.match(re);
    assert.ok(m, `Missing CSS block for ${re}`);
    const vars = {};
    for (const vm of m[1].matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/gi)) {
      vars[vm[1]] = vm[2].trim();
    }
    return vars;
  };
  const light = parseBlock(/:root,\s*:root\[data-theme="light"\]\s*\{([\s\S]*?)\}/);
  const dark = parseBlock(/:root\[data-theme="dark"\]\s*\{([\s\S]*?)\}/);

  const parseColor = (raw) => {
    if (raw.startsWith('#')) {
      const h = raw.slice(1);
      const full =
        h.length === 3
          ? h
              .split('')
              .map((c) => c + c)
              .join('')
          : h;
      return {
        rgb: [parseInt(full.slice(0, 2), 16), parseInt(full.slice(2, 4), 16), parseInt(full.slice(4, 6), 16)],
        a: 1,
      };
    }
    const m = raw.match(/rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)/i);
    assert.ok(m, `Unsupported CSS color: ${raw}`);
    return { rgb: [Number(m[1]), Number(m[2]), Number(m[3])], a: m[4] === undefined ? 1 : Number(m[4]) };
  };
  const blend = (fg, bg) => fg.rgb.map((c, i) => c * fg.a + bg.rgb[i] * (1 - fg.a));
  const lum = ([r, g, b]) => {
    const f = (c) => {
      const n = c / 255;
      return n <= 0.04045 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4;
    };
    return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
  };
  const ratio = (rgb1, rgb2) => {
    const l1 = lum(rgb1);
    const l2 = lum(rgb2);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  };

  assert.equal(light['--accent'].toLowerCase(), '#b84d27');
  assert.equal(light['--accent-hover'].toLowerCase(), '#9e3f1d');
  assert.equal(light['--accent-soft'].toLowerCase(), '#9e3f1d');

  for (const [themeName, vars] of [
    ['light', light],
    ['dark', dark],
  ]) {
    const panel = parseColor(vars['--panel']);
    const bg = parseColor(vars['--bg']);
    const aside = parseColor(vars['--aside-bg']);
    const inset = parseColor(vars['--panel-inset']);
    const diffBg = parseColor(vars['--diff-bg']);

    const pairs = [
      ['primary btn', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent']).rgb],
      ['primary btn .muted', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent']).rgb],
      ['primary hover', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent-hover']).rgb],
      ['primary hover .muted', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent-hover']).rgb],
      ['accent on panel', parseColor(vars['--accent']).rgb, panel.rgb],
      ['accent-soft on panel', parseColor(vars['--accent-soft']).rgb, panel.rgb],
      ['accent-soft on inset', parseColor(vars['--accent-soft']).rgb, inset.rgb],
      [
        'active nav item',
        parseColor(vars['--accent-soft']).rgb,
        blend(parseColor(vars['--accent-bg']), aside),
      ],
      [
        'accent badge on panel',
        parseColor(vars['--accent-soft']).rgb,
        blend(parseColor(vars['--accent-bg']), panel),
      ],
      ['text on panel', parseColor(vars['--text']).rgb, panel.rgb],
      ['text on bg', parseColor(vars['--text']).rgb, bg.rgb],
      ['muted on panel', parseColor(vars['--muted']).rgb, panel.rgb],
      ['muted on aside', parseColor(vars['--muted']).rgb, aside.rgb],
      ['ok banner on panel', parseColor(vars['--ok-text']).rgb, blend(parseColor(vars['--ok-bg']), panel)],
      ['ok badge on aside', parseColor(vars['--ok-text']).rgb, blend(parseColor(vars['--ok-bg']), aside)],
      [
        'ok badge in active nav (composited)',
        parseColor(vars['--ok-text']).rgb,
        blend(parseColor(vars['--ok-bg']), { rgb: blend(parseColor(vars['--accent-bg']), aside), a: 1 }),
      ],
      ['ok badge in active nav (panel)', parseColor(vars['--ok-text']).rgb, panel.rgb],
      ['warn badge in active nav (panel)', parseColor(vars['--warn-text']).rgb, panel.rgb],
      [
        'warn banner on panel',
        parseColor(vars['--warn-text']).rgb,
        blend(parseColor(vars['--warn-bg']), panel),
      ],
      ['err banner on panel', parseColor(vars['--err-text']).rgb, blend(parseColor(vars['--err-bg']), panel)],
      ['diff add', parseColor(vars['--diff-add-fg']).rgb, blend(parseColor(vars['--diff-add-bg']), diffBg)],
      ['diff del', parseColor(vars['--diff-del-fg']).rgb, blend(parseColor(vars['--diff-del-bg']), diffBg)],
    ];
    for (const [label, c1, c2] of pairs) {
      const r = ratio(c1, c2);
      assert.ok(r >= 4.5, `${themeName} ${label} contrast ${r.toFixed(2)}:1 < 4.5:1 WCAG AA`);
    }
  }
});
