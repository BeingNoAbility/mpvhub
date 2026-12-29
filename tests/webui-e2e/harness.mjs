import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { startMockExtServer, startMockMpvServer, startSignedTapServer, writeSeedConfigDir } from './mocks.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
export const REPO_ROOT = path.resolve(__dirname, '..', '..');

function isLoopbackUrl(rawUrl) {
  if (!rawUrl || rawUrl.startsWith('data:') || rawUrl.startsWith('blob:') || rawUrl.startsWith('about:')) {
    return true;
  }
  try {
    const u = new URL(rawUrl);
    return u.hostname === '127.0.0.1' || u.hostname === 'localhost' || u.hostname === '[::1]';
  } catch {
    return false;
  }
}

export function resolveGoBin() {
  if (process.env.GO_BIN?.trim()) return process.env.GO_BIN.trim();
  const winGo = 'C:\\Program Files\\Go\\bin\\go.exe';
  if (process.platform === 'win32' && fs.existsSync(winGo)) return winGo;
  return 'go';
}

export function ensureMpvhubBinary() {
  const existing = process.env.MPVHUB_BIN?.trim();
  if (existing && fs.existsSync(existing)) return { binPath: existing, ownedDir: '' };
  const buildDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mpvhub-e2e-bin-'));
  const binPath = path.join(buildDir, process.platform === 'win32' ? 'mpvhub.exe' : 'mpvhub');
  execFileSync(resolveGoBin(), ['build', '-tags', 'embed_webui', '-o', binPath, './cmd/mpvhub'], {
    cwd: REPO_ROOT,
    env: { ...process.env, CGO_ENABLED: '0' },
    stdio: 'pipe',
  });
  process.env.MPVHUB_BIN = binPath;
  return { binPath, ownedDir: buildDir };
}

export default async function globalSetup() {
  const { ownedDir } = ensureMpvhubBinary();
  return async () => {
    if (ownedDir) fs.rmSync(ownedDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  };
}

export async function createStudioEnv(opts = {}) {
  const { binPath } = ensureMpvhubBinary();
  const rootDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mpvhub-e2e-'));
  const runtimeDir = path.join(rootDir, 'rt');
  const mpvConfigDir = path.join(rootDir, 'mpv-cfg');
  const settingsPath = path.join(rootDir, 'cfg', 'settings.json');
  const cacheDir = path.join(rootDir, 'cache');
  const appdataDir = path.join(rootDir, 'appdata');
  const localAppdataDir = path.join(rootDir, 'localappdata');
  for (const d of [runtimeDir, mpvConfigDir, path.dirname(settingsPath), cacheDir, appdataDir, localAppdataDir]) {
    fs.mkdirSync(d, { recursive: true, mode: 0o700 });
  }
  writeSeedConfigDir(mpvConfigDir, { withBridge: Boolean(opts.withBridge) });
  const tap = await startSignedTapServer();
  const childEnv = {
    ...process.env,
    MPVHUB_SETTINGS_PATH: settingsPath,
    MPVHUB_REGISTRY_URL: tap.url,
    MPVHUB_REGISTRY_PUBKEY: tap.pubkeyEnv,
    MPVHUB_REGISTRY_ALLOW_LOOPBACK: '1',
    MPVHUB_CACHE_DIR: cacheDir,
    APPDATA: appdataDir,
    LOCALAPPDATA: localAppdataDir,
    XDG_CONFIG_HOME: appdataDir,
    XDG_CACHE_HOME: cacheDir,
    XDG_RUNTIME_DIR: runtimeDir,
  };

  let studioProc = null;
  let sleeperProc = null;
  const mockServers = [];

  async function registerWindows(count = 2) {
    const instDir = path.join(runtimeDir, 'instances');
    fs.mkdirSync(instDir, { recursive: true, mode: 0o700 });
    const now = Date.now();
    const uid = crypto.randomBytes(4).toString('hex');
    const mkSock = (idx) => (process.platform === 'win32'
      ? `\\\\.\\pipe\\mpvhub-e2e-${process.pid}-${uid}-${idx}`
      : path.join(runtimeDir, `mpv-${idx}.sock`));
    const titles = ['Alpine Cinema Ep.01 [4K HDR]', 'Studio Preview Window 02'];
    const pids = [process.pid];
    if (count >= 2 && !sleeperProc) {
      sleeperProc = spawn(process.execPath, ['-e', 'setInterval(() => {}, 60000)'], { stdio: 'ignore' });
      pids.push(sleeperProc.pid);
    }
    for (let i = 0; i < Math.min(count, pids.length); i++) {
      const sock = mkSock(i + 1);
      mockServers.push(await startMockMpvServer(sock, titles[i]));
      const pid = pids[i];
      const rec = {
        instanceId: `mpv-${pid}`,
        role: 'mpv',
        pid,
        mpvPid: pid,
        mpvSocket: sock,
        mpvConfigDir,
        mediaTitle: titles[i],
        startedAt: now - i * 1000,
      };
      fs.writeFileSync(path.join(instDir, `${rec.instanceId}.json`), JSON.stringify(rec), { mode: 0o600 });
    }
    const extId = 'ext-demo-1';
    const extSecret = crypto.randomBytes(32).toString('hex');
    const extStarted = now - 500;
    const extSrv = await startMockExtServer(extId, extStarted, extSecret);
    mockServers.push(extSrv);
    const extRec = {
      instanceId: extId,
      role: 'extension',
      pid: process.pid,
      mpvPid: process.pid,
      mpvSocket: mockServers[0].socketPath,
      mpvConfigDir,
      rpcNetwork: 'tcp',
      rpcAddr: `127.0.0.1:${extSrv.port}`,
      rpcSecret: extSecret,
      mediaTitle: titles[0],
      startedAt: extStarted,
    };
    fs.writeFileSync(path.join(instDir, `${extId}.json`), JSON.stringify(extRec), { mode: 0o600 });
  }

  async function stopStudio() {
    if (!studioProc) return;
    const proc = studioProc;
    studioProc = null;
    if (proc.exitCode === null) {
      try {
        execFileSync(binPath, ['stop', '-runtime-dir', runtimeDir], { env: childEnv, timeout: 3000, stdio: 'ignore' });
      } catch { /* fallback to kill */ }
      await new Promise((resolve) => {
        if (proc.exitCode !== null) return resolve();
        const timer = setTimeout(() => {
          try { proc.kill('SIGKILL'); } catch { /* ignore */ }
          resolve();
        }, 2500);
        proc.once('exit', () => { clearTimeout(timer); resolve(); });
      });
    }
  }

  async function startStudio() {
    await stopStudio();
    const proc = spawn(
      binPath,
      ['studio', '-no-browser', '-no-idle-exit', '-runtime-dir', runtimeDir, '-mpv-config-dir', mpvConfigDir],
      { env: childEnv, stdio: ['ignore', 'pipe', 'pipe'] },
    );
    studioProc = proc;
    let out = '';
    const bootstrapUrl = await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error(`mpvhub studio startup timeout. Output:\n${out}`)), 15_000);
      const onData = (chunk) => {
        out += chunk.toString('utf8');
        const m = out.match(/http:\/\/127\.0\.0\.1:\d+\/#token=[0-9a-fA-F]+/);
        if (m) {
          clearTimeout(timer);
          resolve(m[0]);
        }
      };
      proc.stdout.on('data', onData);
      proc.stderr.on('data', onData);
      proc.once('exit', (code) => {
        clearTimeout(timer);
        reject(new Error(`mpvhub studio exited early (code=${code}). Output:\n${out}`));
      });
    });
    const baseUrl = bootstrapUrl.split('/#token=')[0];
    return { bootstrapUrl, baseUrl, port: Number(new URL(baseUrl).port) };
  }

  if (opts.withWindows) await registerWindows(opts.windowCount ?? 2);
  const started = await startStudio();
  return {
    ...started,
    rootDir,
    runtimeDir,
    mpvConfigDir,
    settingsPath,
    registerWindows,
    restartStudio: startStudio,
    async close() {
      await stopStudio();
      if (sleeperProc) {
        try { sleeperProc.kill('SIGKILL'); } catch { /* ignore */ }
        sleeperProc = null;
      }
      await Promise.allSettled([tap.close(), ...mockServers.map((s) => s.close())]);
      fs.rmSync(rootDir, { recursive: true, force: true, maxRetries: 6, retryDelay: 120 });
    },
  };
}

export async function attachPageGuards(page) {
  const pageErrors = [];
  const consoleErrors = [];
  const externalRequests = [];
  const allowedStatuses = new Set();
  page.on('pageerror', (err) => pageErrors.push(String(err?.message || err)));
  page.on('console', (msg) => {
    if (msg.type() !== 'error') return;
    const text = msg.text();
    const m = text.match(/Failed to load resource: the server responded with a status of (\d{3})\b/);
    if (m && allowedStatuses.has(Number(m[1]))) {
      return;
    }
    consoleErrors.push(text);
  });
  await page.route('**/*', (route) => {
    const url = route.request().url();
    if (isLoopbackUrl(url)) return route.continue();
    externalRequests.push(url);
    return route.abort('blockedbyclient');
  });
  async function withExpectedHttpErrors(statuses, fn) {
    for (const s of statuses) allowedStatuses.add(s);
    try {
      return await fn();
    } finally {
      await page.waitForTimeout(100);
      for (const s of statuses) allowedStatuses.delete(s);
    }
  }
  return {
    pageErrors,
    consoleErrors,
    externalRequests,
    withExpectedHttpErrors,
    withExpectedAuthErrors(fn) {
      return withExpectedHttpErrors([401, 429], fn);
    },
    assertClean() {
      if (externalRequests.length > 0) throw new Error(`External network calls blocked: ${externalRequests.join(', ')}`);
      if (pageErrors.length > 0) throw new Error(`Unexpected pageerror(s): ${pageErrors.join(' | ')}`);
      if (consoleErrors.length > 0) throw new Error(`Unexpected console.error(s): ${consoleErrors.join(' | ')}`);
    },
  };
}

export async function startCompanionFromAdmin(adminPage) {
  await adminPage.locator('aside nav button').filter({ hasText: /Phone Remote|Phone Companion/ }).click();
  const startBtn = adminPage.getByRole('button', { name: /Start Phone Remote|Start Companion/ }).first();
  if (await startBtn.isVisible().catch(() => false)) {
    await startBtn.click();
  }
  const urlInput = adminPage.locator('#comp-phone-url');
  await urlInput.waitFor({ state: 'visible' });
  const rawUrl = await urlInput.inputValue();
  const port = new URL(rawUrl).port;
  const code = (await adminPage.locator('div[style*="letter-spacing: 6px"]').textContent() || '').trim();
  return { companionUrl: `http://127.0.0.1:${port}/companion/`, pin: code, port: Number(port) };
}
