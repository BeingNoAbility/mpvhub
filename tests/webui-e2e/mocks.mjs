import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import path from 'node:path';
import zlib from 'node:zlib';

function listenHttp(server) {
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      resolve(typeof addr === 'object' && addr ? addr.port : 0);
    });
  });
}

function closeServer(server, sockets = new Set()) {
  for (const s of sockets) s.destroy();
  sockets.clear();
  return new Promise((resolve) => server.close(() => resolve()));
}

function readJsonBody(req) {
  return new Promise((resolve) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      try {
        resolve(JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}'));
      } catch {
        resolve({});
      }
    });
  });
}

const SHADER_PRESETS = [
  {
    id: 'mild',
    label: 'Mild',
    default: true,
    l10n: { 'zh-CN': { label: '柔和' } },
    shaders: [{ path: '~~/shaders/hdr_sharpen.glsl', stage: 'sharpen' }],
  },
  {
    id: 'crisp',
    label: 'Crisp',
    l10n: { 'zh-CN': { label: '清晰' } },
    shaders: [{ path: '~~/shaders/hdr_sharpen.glsl', stage: 'sharpen' }],
  },
];

export async function startSignedTapServer() {
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ed25519');
  const pubHex = Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url').toString('hex');
  const keyId = 'e2e-key-1';
  const nowSec = Math.floor(Date.now() / 1000) - 60;
  const expiresSec = nowSec + 14 * 86400;
  const dummySha = 'a'.repeat(64);
  let indexGz = Buffer.alloc(0);
  let sigJson = '';

  const sockets = new Set();
  const server = http.createServer((req, res) => {
    const reqPath = (req.url || '/').split('?')[0];
    if (reqPath === '/index.v1.json.gz') {
      res.writeHead(200, { 'Content-Type': 'application/gzip' });
      return res.end(indexGz);
    }
    if (reqPath === '/index.v1.sig.json') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(sigJson);
    }
    res.writeHead(404);
    return res.end('not found');
  });
  server.on('connection', (s) => {
    sockets.add(s);
    s.on('close', () => sockets.delete(s));
  });
  const port = await listenHttp(server);
  const baseUrl = `http://127.0.0.1:${port}`;
  const indexObj = {
    formatVersion: 1,
    serial: 1,
    generatedAt: nowSec,
    packages: [
      {
        schemaVersion: 1,
        id: 'demo/cinema-osc',
        name: 'Cinema OSC',
        summary: 'Clean modern player overlay with chapter indicators',
        l10n: { 'zh-CN': { name: '影院界面', summary: '简洁现代播放器控制栏' } },
        category: 'ui',
        version: '1.2.0',
        license: 'MIT',
        provides: ['slot:osc'],
        artifacts: [{ os: 'any', arch: 'any', url: `${baseUrl}/blobs/cinema-osc.tar.gz`, sha256: dummySha, size: 128, format: 'tar.gz' }],
        mpvConfPatches: { osc: 'no', 'osd-bar': 'no' },
      },
      {
        schemaVersion: 1,
        id: 'demo/hdr-sharpen',
        name: 'HDR Sharpen',
        summary: 'Lightweight adaptive sharpening shader pack',
        l10n: { 'zh-CN': { name: 'HDR 轻量锐化', summary: '轻量级自适应锐化滤镜包' } },
        category: 'shader',
        version: '1.0.0',
        license: 'MIT',
        artifacts: [{ os: 'any', arch: 'any', url: `${baseUrl}/blobs/hdr-sharpen.tar.gz`, sha256: dummySha, size: 128, format: 'tar.gz' }],
        shaderPresets: SHADER_PRESETS,
      },
    ],
    recipes: [{
      schemaVersion: 1,
      id: 'offline-cinema',
      name: 'Offline Cinema Pack',
      description: 'Curated HDR and clean UI starter pack for offline E2E tests',
      l10n: { 'zh-CN': { name: '离线影院套装', description: '离线端到端测试推荐套装' } },
      packages: ['demo/cinema-osc', 'demo/hdr-sharpen'],
      options: { profile: 'high-quality', hwdec: 'auto-safe' },
    }],
  };
  const canonical = Buffer.from(JSON.stringify(indexObj), 'utf8');
  indexGz = zlib.gzipSync(canonical);
  const indexSha256 = crypto.createHash('sha256').update(canonical).digest('hex');
  const payload = `mpvhub-index-v1\nv=1\nsha256=${indexSha256}\nsize=${canonical.length}\nserial=1\ngenerated=${nowSec}\nexpires=${expiresSec}\n`;
  const sigHex = crypto.sign(null, Buffer.from(payload, 'utf8'), privateKey).toString('hex');
  sigJson = JSON.stringify({
    formatVersion: 1,
    indexSha256,
    indexSize: canonical.length,
    serial: 1,
    generatedAt: nowSec,
    expiresAt: expiresSec,
    signatures: [{ keyId, sig: sigHex }],
  });
  return { url: baseUrl, pubkeyEnv: `${keyId}:${pubHex}`, close: () => closeServer(server, sockets) };
}

export async function startMockMpvServer(socketPath, mediaTitle) {
  const state = {
    pause: false,
    'time-pos': 125.5,
    duration: 1440,
    volume: 85,
    speed: 1,
    height: 1080,
    'media-title': mediaTitle,
    'glsl-shaders': [],
    'hwdec-current': 'auto-safe',
    'frame-drop-count': 0,
    'estimated-vf-fps': 24,
    'input-conf': '',
    'input-bindings': [
      { key: 'SPACE', cmd: 'cycle pause', section: 'default', priority: 13, owner: '', is_weak: false, comment: 'Toggle Pause' },
      { key: 'Alt+h', cmd: 'script-binding hdr_sharpen/toggle', section: 'default', priority: 13, owner: '', is_weak: false },
      { key: 'i', cmd: 'script-binding stats/display-stats', section: 'default', priority: 10, owner: 'stats', is_weak: true },
      { key: 'f', cmd: 'cycle fullscreen', section: 'default', priority: 0, owner: '', is_weak: true },
    ],
  };
  const sockets = new Set();
  const server = net.createServer((conn) => {
    sockets.add(conn);
    let buf = '';
    conn.on('close', () => sockets.delete(conn));
    conn.on('data', (chunk) => {
      buf += chunk.toString('utf8');
      for (let nl = buf.indexOf('\n'); nl >= 0; nl = buf.indexOf('\n')) {
        const line = buf.slice(0, nl).trim();
        buf = buf.slice(nl + 1);
        if (!line) continue;
        try {
          const msg = JSON.parse(line);
          const cmd = Array.isArray(msg.command) ? msg.command : [];
          let data;
          if (cmd[0] === 'get_property') data = state[cmd[1]] ?? null;
          else if (cmd[0] === 'set_property') state[cmd[1]] = cmd[2];
          else if (cmd[0] === 'cycle' && cmd[1] === 'pause') state.pause = !state.pause;
          else if (cmd[0] === 'add' && cmd[1] === 'volume') {
            state.volume = Math.max(0, Math.min(150, Number(state.volume) + Number(cmd[2] || 0)));
          } else if (cmd[0] === 'seek') {
            const delta = Number(cmd[1] || 0);
            state['time-pos'] = cmd[2] === 'absolute' ? delta : Math.max(0, Number(state['time-pos']) + delta);
          } else if (cmd[0] === 'expand-path') {
            data = String(cmd[1] || '');
          } else if (cmd[0] === 'keybind') {
            const key = String(cmd[1] || '');
            const bindCmd = String(cmd[2] || '');
            const comment = String(cmd[3] || '');
            if (key && bindCmd) {
              const rest = state['input-bindings'].filter((b) => !(b.key === key && (b.section || 'default') === 'default'));
              rest.push({ key, cmd: bindCmd, section: 'default', priority: 13, owner: '', is_weak: false, comment });
              state['input-bindings'] = rest;
            }
          }
          conn.write(`${JSON.stringify({ request_id: msg.request_id, error: 'success', ...(data !== undefined ? { data } : {}) })}\n`);
        } catch { /* ignore malformed IPC line */ }
      }
    });
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(socketPath, resolve);
  });
  return { state, socketPath, close: () => closeServer(server, sockets) };
}

function buildExtAdminSchema(cfg, isZh) {
  return {
    protocolVersion: 'ext-v1',
    schemaVersion: 1,
    pluginId: 'demo/e2e-ext',
    displayName: isZh ? '示例扩展' : 'Demo Companion',
    configFile: 'script-opts/demo_e2e_ext.json',
    configMode: '0644',
    capabilities: { adminSchema: true, adminTune: true, adminSave: true, adminAction: true },
    statusItems: [{ label: isZh ? '同步状态' : 'Sync Status', value: isZh ? '中文就绪' : 'English Ready' }],
    actions: [{ id: 'ping', label: isZh ? '检测连接' : 'Check Connection', variant: 'primary' }],
    groups: [{ id: 'general', label: isZh ? '常规参数' : 'General Settings' }],
    fields: [
      { key: 'enabled', group: 'general', label: isZh ? '启用覆盖层' : 'Enable Overlay', type: 'bool', live: true },
      { key: 'opacity', group: 'general', label: isZh ? '不透明度' : 'Overlay Opacity', type: 'range', min: 0.2, max: 1, step: 0.1, live: true },
      { key: 'label', group: 'general', label: isZh ? '显示标签' : 'Display Label', type: 'string' },
    ],
    values: { ...cfg },
  };
}

function buildExtCompanionManifest(isZh) {
  return {
    protocolVersion: 'ext-v1',
    schemaVersion: 1,
    pluginId: 'demo/e2e-ext',
    displayName: isZh ? '示例扩展' : 'Demo Companion',
    statusMetric: { key: 'statusBadge', label: isZh ? '扩展状态' : 'Ext Status' },
    tabs: [
      {
        id: 'controls',
        label: isZh ? '实时控制' : 'Live Controls',
        primitive: 'controls',
        title: isZh ? '示例扩展控制' : 'Demo Extension Controls',
        metrics: [{ key: 'statusBadge', label: isZh ? '同步状态' : 'Sync State' }],
        toggles: [{ key: 'enabled', label: isZh ? '覆盖层' : 'Overlay', onLabel: isZh ? '已开启' : 'On', offLabel: isZh ? '已关闭' : 'Off' }],
        sliders: [{ key: 'opacity', label: isZh ? '不透明度' : 'Opacity', min: 0.2, max: 1, step: 0.1, format: 'percent' }],
      },
      {
        id: 'browse',
        label: isZh ? '文件浏览' : 'Media Browser',
        primitive: 'browser',
        title: isZh ? '本地文件浏览器' : 'Local Media Browser',
        browseEndpoint: '/ext/v1/companion/browse',
        selectEndpoint: '/ext/v1/companion/select',
        searchable: true,
        initialLoad: true,
        placeholder: isZh ? '搜索本地媒体...' : 'Search local media...',
      },
      {
        id: 'feed',
        label: isZh ? '剧集评论' : 'Episode Feed',
        primitive: 'feed',
        title: isZh ? '剧集讨论' : 'Episode Discussion',
        endpoint: '/ext/v1/companion/feed',
        maskedToggle: true,
      },
    ],
  };
}

export async function startMockExtServer(instanceId, startedAt, rpcSecret) {
  const cfg = { enabled: true, opacity: 0.8, label: 'Studio Demo' };
  let revision = 1;
  const sockets = new Set();
  const sendJson = (res, status, obj) => {
    res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' });
    res.end(JSON.stringify(obj));
  };
  const server = http.createServer(async (req, res) => {
    if (req.headers.authorization !== `Bearer ${rpcSecret}`) return sendJson(res, 401, { error: 'unauthorized' });
    const reqPath = (req.url || '/').split('?')[0];
    const isZh = /^zh\b/i.test(String(req.headers['x-mpvhub-locale'] || ''));
    if (req.method === 'GET' && reqPath === '/ext/v1/health') {
      return sendJson(res, 200, {
        ok: true,
        protocolVersion: 'ext-v1',
        instanceId,
        startedAt,
        extensions: [{
          protocolVersion: 'ext-v1',
          pluginId: 'demo/e2e-ext',
          displayName: 'Demo Companion',
          displayNameL10n: { 'zh-CN': '示例扩展' },
          configFile: 'script-opts/demo_e2e_ext.json',
          configMode: '0644',
          capabilities: {
            adminSchema: true, adminTune: true, adminSave: true, adminAction: true,
            companionManifest: true, companionState: true, companionTune: true, companionAction: true,
          },
          allowedCompanionRoutes: [
            'GET /ext/v1/companion/browse',
            'POST /ext/v1/companion/select',
            'GET /ext/v1/companion/feed',
          ],
        }],
      });
    }
    if (req.method === 'GET' && reqPath === '/ext/v1/admin/schema') return sendJson(res, 200, buildExtAdminSchema(cfg, isZh));
    if (req.method === 'POST' && reqPath === '/ext/v1/admin/tune') {
      const body = await readJsonBody(req);
      for (const k of ['enabled', 'opacity', 'label']) if (k in body) cfg[k] = body[k];
      revision += 1;
      return sendJson(res, 200, { ok: true, revision });
    }
    if (req.method === 'POST' && reqPath === '/ext/v1/admin/validate') {
      const body = await readJsonBody(req);
      const next = { ...cfg, ...(body.values || {}) };
      return sendJson(res, 200, { valid: true, renderedText: `${JSON.stringify(next, null, 2)}\n`, normalizedValues: next });
    }
    if (req.method === 'POST' && reqPath === '/ext/v1/admin/reload') return sendJson(res, 200, { ok: true });
    if (req.method === 'POST' && reqPath === '/ext/v1/admin/action') {
      return sendJson(res, 200, { ok: true, message: isZh ? '扩展响应正常' : 'Extension check OK' });
    }
    if (req.method === 'GET' && reqPath === '/ext/v1/companion/manifest') return sendJson(res, 200, buildExtCompanionManifest(isZh));
    if (req.method === 'GET' && reqPath === '/ext/v1/companion/state') {
      return sendJson(res, 200, { revision, state: { ...cfg, statusBadge: isZh ? '中文就绪' : 'English Ready' } });
    }
    if (req.method === 'POST' && (reqPath === '/ext/v1/companion/tune' || reqPath === '/ext/v1/companion/action')) {
      const body = await readJsonBody(req);
      for (const k of ['enabled', 'opacity']) if (k in body) cfg[k] = body[k];
      revision += 1;
      return sendJson(res, 200, { ok: true, revision, state: { ...cfg, statusBadge: isZh ? '中文就绪' : 'English Ready' } });
    }
    if (req.method === 'GET' && reqPath === '/ext/v1/companion/browse') {
      return sendJson(res, 200, {
        status: 'ready',
        header: isZh ? '本地媒体库' : 'Local Library',
        items: [
          { id: 'f1', title: '01_Alpine_Cinema_21x9_HDR.mkv', subtitle: '4K HDR10 · 21:9 · 12.4 GiB', badge: 'MKV', active: true },
          { id: 'f2', title: '02_Director_Commentary_Track.mkv', subtitle: '1080p · AAC', badge: 'MKV' },
        ],
      });
    }
    if (req.method === 'POST' && reqPath === '/ext/v1/companion/select') {
      return sendJson(res, 200, { ok: true, message: isZh ? '已选择媒体' : 'Selected media' });
    }
    if (req.method === 'GET' && reqPath === '/ext/v1/companion/feed') {
      return sendJson(res, 200, {
        status: 'ready',
        header: isZh ? '最新讨论' : 'Latest Discussion',
        total: 1,
        items: [{
          id: 'c1',
          title: isZh ? '第一话观后感' : 'Episode 1 Impressions',
          subtitle: 'Reviewer A',
          badge: isZh ? '含剧透' : 'Spoiler',
          body: {
            nodes: [
              { kind: 'text', text: isZh ? '开场分镜非常震撼，而且 ' : 'Opening sequence looks great, and ' },
              { kind: 'styled', style: 'masked', children: [{ kind: 'text', text: isZh ? '隐藏结局伏笔已揭晓' : 'the hidden finale twist is revealed' }] },
            ],
          },
        }],
      });
    }
    return sendJson(res, 404, { error: 'not_found' });
  });
  server.on('connection', (s) => {
    sockets.add(s);
    s.on('close', () => sockets.delete(s));
  });
  const port = await listenHttp(server);
  return { port, close: () => closeServer(server, sockets) };
}

export function writeSeedConfigDir(mpvConfigDir, { withBridge = false } = {}) {
  fs.mkdirSync(path.join(mpvConfigDir, '.mpvhub'), { recursive: true });
  fs.mkdirSync(path.join(mpvConfigDir, 'scripts'), { recursive: true });
  fs.mkdirSync(path.join(mpvConfigDir, 'script-opts'), { recursive: true });
  fs.writeFileSync(path.join(mpvConfigDir, 'mpv.conf'), 'profile=gpu-hq\nhwdec=no\nvolume=80\n', 'utf8');
  fs.writeFileSync(
    path.join(mpvConfigDir, 'input.conf'),
    [
      '# Seed user bindings',
      'SPACE cycle pause #! Playback > Toggle Pause',
      '# >>> mpvhub-managed-begin (managed by mpvhub, do not edit inside) >>>',
      '# --- Plugin: demo/hdr-sharpen ---',
      'Alt+h script-binding hdr_sharpen/toggle # Toggle HDR Sharpen',
      '# <<< mpvhub-managed-end <<<',
      'Alt+h show-text "user overrides plugin"',
      '',
    ].join('\n'),
    'utf8',
  );
  if (withBridge) {
    fs.writeFileSync(path.join(mpvConfigDir, 'scripts', 'mpvhub.lua'), '-- mock mpvhub bridge\n', 'utf8');
    fs.writeFileSync(path.join(mpvConfigDir, 'script-opts', 'mpvhub.conf'), 'open_key=Ctrl+,\n', 'utf8');
  }
  fs.writeFileSync(
    path.join(mpvConfigDir, 'script-opts', 'demo_e2e_ext.json'),
    `${JSON.stringify({ enabled: true, opacity: 0.8, label: 'Studio Demo' }, null, 2)}\n`,
    'utf8',
  );
  const lockfile = {
    version: 1,
    packages: {
      'demo/hdr-sharpen': {
        id: 'demo/hdr-sharpen',
        name: 'HDR Sharpen',
        l10n: { 'zh-CN': { name: 'HDR 轻量锐化', summary: '轻量级自适应锐化滤镜包' } },
        version: '1.0.0',
        sourceId: 'official',
        status: 'enabled',
        installReason: 'explicit',
        files: [{ path: 'shaders/hdr_sharpen.glsl', sha256: 'b'.repeat(64), kind: 'shader' }],
        shaderPresets: SHADER_PRESETS,
        inputBindings: [
          {
            key: 'Alt+h',
            command: 'script-binding hdr_sharpen/toggle',
            comment: 'Toggle HDR Sharpen',
            mode: 'press',
          },
        ],
        installedAt: Date.now(),
      },
    },
  };
  fs.writeFileSync(path.join(mpvConfigDir, '.mpvhub', 'lockfile.json'), `${JSON.stringify(lockfile, null, 2)}\n`, 'utf8');
}
