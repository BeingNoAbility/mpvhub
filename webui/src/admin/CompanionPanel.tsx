import { useEffect, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';

export interface CompanionStatus {
  running: boolean;
  port: number;
  selectedIp: string;
  baseUrl?: string;
  activeDevices: number;
  lanInterfaces: { name: string; ip: string; default: boolean }[];
  pairing?: {
    shortCode: string;
    expiresAt: number;
    pairUrl: string;
    qrSvg: string;
  };
}

export function CompanionPanel({
  status,
  onStatusChange,
}: {
  status: CompanionStatus | null;
  onStatusChange: (next: CompanionStatus) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [selectedIp, setSelectedIp] = useState(status?.selectedIp || '');
  const [nowMs, setNowMs] = useState(Date.now());
  const [msg, setMsg] = useState('');

  useEffect(() => {
    if (status?.selectedIp && !selectedIp) {
      setSelectedIp(status.selectedIp);
    }
  }, [status?.selectedIp]);

  useEffect(() => {
    if (!status?.running || !status.pairing) return;
    const t = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [status?.running, status?.pairing?.expiresAt]);

  const remainSec = status?.pairing ? Math.max(0, Math.ceil((status.pairing.expiresAt - nowMs) / 1000)) : 0;

  const refreshForIp = async (ip: string) => {
    setSelectedIp(ip);
    try {
      const next = await adminGet<CompanionStatus>(`/api/admin/companion/status?ip=${encodeURIComponent(ip)}`);
      onStatusChange(next);
    } catch (e) {
      setMsg((e as Error).message);
    }
  };

  const toggleCompanion = async () => {
    setBusy(true);
    setMsg('');
    try {
      const endpoint = status?.running ? '/api/admin/companion/stop' : '/api/admin/companion/start';
      const next = await adminPost<CompanionStatus>(endpoint, { ip: selectedIp });
      onStatusChange(next);
    } catch (e) {
      setMsg((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const refreshPairing = async () => {
    setBusy(true);
    setMsg('');
    try {
      const next = await adminPost<CompanionStatus>('/api/admin/companion/refresh-pairing', { ip: selectedIp });
      onStatusChange(next);
    } catch (e) {
      setMsg((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const revokeAll = async () => {
    setBusy(true);
    setMsg('');
    try {
      const next = await adminPost<CompanionStatus>('/api/admin/companion/revoke-all', {});
      onStatusChange(next);
      setMsg('已立即断开所有已配对手机设备并作废旧配对码');
    } catch (e) {
      setMsg((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const qrSrc = status?.pairing?.qrSvg
    ? `data:image/svg+xml;charset=utf-8,${encodeURIComponent(status.pairing.qrSvg)}`
    : '';

  return (
    <div class="stack">
      <div class="card row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>手机副屏伴侣（Opt-in 物理隔离局域网面）</h2>
          <div class="small muted">
            独立端口与路由表，零写盘、零安装、零文件浏览接口；仅提供多窗口播控与扩展插件声明的只读视图及内存级微调。
          </div>
        </div>
        <div class="row">
          <span class={status?.running ? 'badge ok' : 'badge'}>
            {status?.running ? `运行中 · 端口 ${status.port}` : '已关闭'}
          </span>
          <button class={status?.running ? 'danger' : 'primary'} onClick={() => void toggleCompanion()} disabled={busy}>
            {status?.running ? '关闭手机副屏' : '开启手机副屏'}
          </button>
        </div>
      </div>

      {msg && <div class="banner">{msg}</div>}

      {status?.running && (
        <div class="card" style={{ display: 'grid', gridTemplateColumns: 'minmax(220px, 240px) 1fr', gap: '20px', alignItems: 'start' }}>
          <div class="stack" style={{ alignItems: 'center' }}>
            {qrSrc && remainSec > 0 ? (
              <img
                src={qrSrc}
                alt="手机扫码配对二维码"
                style={{ width: '220px', height: '220px', borderRadius: '10px', background: '#fff', padding: '6px' }}
              />
            ) : (
              <div class="card small muted" style={{ width: '220px', height: '220px', display: 'grid', placeItems: 'center', textAlign: 'center' }}>
                配对码已过期或已使用，点击右侧「刷新配对码」重新生成
              </div>
            )}
            <button onClick={() => void refreshPairing()} disabled={busy} style={{ width: '100%' }}>
              刷新 60 秒配对码
            </button>
          </div>

          <div class="stack">
            <div class="stack" style={{ gap: '6px' }}>
              <label class="small muted">选择本机局域网网卡（避开 Docker / WSL / VPN 虚拟网卡）</label>
              <select value={selectedIp} onChange={(e) => void refreshForIp((e.target as HTMLSelectElement).value)}>
                {(status.lanInterfaces || []).map((ni) => (
                  <option key={ni.ip} value={ni.ip}>
                    {ni.ip} ({ni.name}){ni.default ? ' · 默认出口' : ''}
                  </option>
                ))}
              </select>
            </div>

            {status.baseUrl && (
              <div class="stack" style={{ gap: '4px' }}>
                <label class="small muted">手机浏览器访问地址</label>
                <input type="text" readOnly value={status.baseUrl} onClick={(e) => (e.target as HTMLInputElement).select()} />
              </div>
            )}

            {status.pairing && remainSec > 0 && (
              <div class="row between card" style={{ background: '#11151e' }}>
                <div>
                  <div class="small muted">6 位手动配对码（全局错误 5 次立即作废）</div>
                  <div style={{ fontSize: '26px', fontWeight: 700, letterSpacing: '6px', marginTop: '4px' }}>
                    {status.pairing.shortCode}
                  </div>
                </div>
                <span class="badge warn">剩余 {remainSec}s</span>
              </div>
            )}

            <div class="row between">
              <span class="small muted">当前已配对设备数：{status.activeDevices}</span>
              <button class="danger" onClick={() => void revokeAll()} disabled={busy}>
                一键断开所有副屏设备
              </button>
            </div>

            <div class="small muted">
              提示：若手机无法打开，请确认手机与电脑在同一 Wi-Fi 局域网，并在系统防火墙放行入站端口 {status.port}。
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
