import { useEffect, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { IconShield, IllustPhoneRemote } from '../shared/Icons';
import { adminGet, adminPost } from './api';
import { useUiMode } from './uiMode';

export interface LANInterface {
  name: string;
  ip: string;
  default: boolean;
  virtual?: boolean;
}

export interface CompanionStatus {
  running: boolean;
  port: number;
  selectedIp: string;
  baseUrl?: string;
  activeDevices: number;
  lanInterfaces: LANInterface[];
  pairing?: {
    shortCode: string;
    expiresAt: number;
    pairUrl: string;
    qrSvg: string;
  };
}

function CompanionShowcaseCard({
  isPro,
  busy,
  onStart,
}: {
  isPro: boolean;
  busy: boolean;
  onStart: () => void;
}) {
  const { t } = useI18n();
  return (
    <div class="card companion-showcase">
      <IllustPhoneRemote />
      <div class="stack" style={{ gap: '12px' }}>
        <h3 style={{ margin: 0, fontSize: '18px' }}>{t('compAdmin.showcaseTitle')}</h3>
        <div class="small muted" style={{ maxWidth: '520px' }}>
          {t('compAdmin.showcaseLead')}
        </div>
        <div class="stack small" style={{ gap: '8px' }}>
          <div class="row" style={{ gap: '9px' }}>
            <span class="step-dot">1</span>
            <span>{t('compAdmin.showcaseStep1')}</span>
          </div>
          <div class="row" style={{ gap: '9px' }}>
            <span class="step-dot">2</span>
            <span>{t('compAdmin.showcaseStep2')}</span>
          </div>
        </div>
        <div class="row" style={{ gap: '12px', paddingTop: '6px' }}>
          <button type="button" class="primary" onClick={onStart} disabled={busy}>
            {isPro ? t('compAdmin.btnStart') : t('compAdmin.simpleBtnStart')}
          </button>
          <span class="row small muted" style={{ gap: '5px' }}>
            <IconShield size={14} />
            <span>{t('compAdmin.showcaseSafe')}</span>
          </span>
        </div>
      </div>
    </div>
  );
}

function CompanionActiveCard({
  status,
  isPro,
  busy,
  remainSec,
  effectiveIp,
  selectedIface,
  nicOpen,
  onNicOpenChange,
  onRefreshForIp,
  onRefreshPairing,
  onRevokeAll,
}: {
  status: CompanionStatus;
  isPro: boolean;
  busy: boolean;
  remainSec: number;
  effectiveIp: string;
  selectedIface?: LANInterface;
  nicOpen: boolean;
  onNicOpenChange: (open: boolean) => void;
  onRefreshForIp: (ip: string) => void;
  onRefreshPairing: () => void;
  onRevokeAll: () => void;
}) {
  const { t } = useI18n();
  const qrSrc = status.pairing?.qrSvg
    ? `data:image/svg+xml;charset=utf-8,${encodeURIComponent(status.pairing.qrSvg)}`
    : '';

  const networkControls = (
    <div class="stack" style={{ gap: '10px', marginTop: isPro ? 0 : '10px' }}>
      {selectedIface?.virtual && (
        <div class="banner small" role="status" aria-live="polite">
          {t('compAdmin.virtualNicWarn', { ip: selectedIface.ip, name: selectedIface.name })}
        </div>
      )}
      <div class="stack" style={{ gap: '6px' }}>
        <label class="small muted" htmlFor="comp-lan-select">
          {t('compAdmin.selectLan')}
        </label>
        <select
          id="comp-lan-select"
          value={effectiveIp}
          onChange={(e) => onRefreshForIp((e.target as HTMLSelectElement).value)}
        >
          {(status.lanInterfaces || []).map((ni) => (
            <option key={ni.ip} value={ni.ip}>
              {ni.ip} ({ni.name}){ni.default ? t('compAdmin.defaultNic') : ''}
              {ni.virtual ? t('compAdmin.virtualNicTag') : ''}
            </option>
          ))}
        </select>
      </div>
      <div class="small muted">{t('compAdmin.firewallTip', { port: status.port })}</div>
    </div>
  );

  return (
    <div
      class="card"
      style={{
        display: 'grid',
        gridTemplateColumns: 'minmax(220px, 240px) 1fr',
        gap: '22px',
        alignItems: 'start',
      }}
    >
      <div class="stack" style={{ alignItems: 'center' }}>
        {qrSrc && remainSec > 0 ? (
          <img
            src={qrSrc}
            alt={t('compAdmin.qrAlt')}
            style={{
              width: '220px',
              height: '220px',
              borderRadius: '10px',
              background: '#fff',
              padding: '6px',
            }}
          />
        ) : (
          <div
            class="card inset small muted"
            style={{
              width: '220px',
              height: '220px',
              display: 'grid',
              placeItems: 'center',
              textAlign: 'center',
            }}
          >
            {t('compAdmin.qrExpired')}
          </div>
        )}
        <button type="button" onClick={onRefreshPairing} disabled={busy} style={{ width: '100%' }}>
          {t('compAdmin.refreshCode')}
        </button>
      </div>

      <div class="stack">
        {status.pairing && remainSec > 0 && (
          <div class="row between card inset">
            <div>
              <div class="small muted">{t('compAdmin.shortCodeLabel')}</div>
              <div
                style={{
                  fontSize: '26px',
                  fontWeight: 700,
                  letterSpacing: '6px',
                  marginTop: '4px',
                  fontFamily: 'monospace',
                }}
              >
                {status.pairing.shortCode}
              </div>
            </div>
            <span class="badge warn">{t('compAdmin.remainSec', { sec: remainSec })}</span>
          </div>
        )}

        {status.baseUrl && (
          <div class="stack" style={{ gap: '4px' }}>
            <label class="small muted" htmlFor="comp-phone-url">
              {t('compAdmin.phoneUrl')}
            </label>
            <input
              id="comp-phone-url"
              type="text"
              readOnly
              value={status.baseUrl}
              onClick={(e) => (e.target as HTMLInputElement).select()}
            />
          </div>
        )}

        <div class="row between">
          <span class="small muted">{t('compAdmin.pairedDevices', { count: status.activeDevices })}</span>
          <button type="button" class="danger" onClick={onRevokeAll} disabled={busy}>
            {t('compAdmin.revokeAll')}
          </button>
        </div>

        {isPro ? (
          networkControls
        ) : (
          <details
            class="disclosure"
            open={nicOpen}
            onToggle={(e) => onNicOpenChange((e.currentTarget as HTMLDetailsElement).open)}
          >
            <summary>▸ {t('compAdmin.advNetwork')}</summary>
            {networkControls}
          </details>
        )}
      </div>
    </div>
  );
}

export function CompanionPanel({
  status,
  onStatusChange,
}: {
  status: CompanionStatus | null;
  onStatusChange: (next: CompanionStatus) => void;
}) {
  const { t } = useI18n();
  const { isPro } = useUiMode();
  const [busy, setBusy] = useState(false);
  const [selectedIp, setSelectedIp] = useState(status?.selectedIp || '');
  const [nowMs, setNowMs] = useState(Date.now());
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);
  const [nicOpen, setNicOpen] = useState(false);

  const statusSelectedIp = status?.selectedIp;
  useEffect(() => {
    if (statusSelectedIp && !selectedIp) {
      setSelectedIp(statusSelectedIp);
    }
  }, [statusSelectedIp, selectedIp]);

  const isRunning = Boolean(status?.running);
  const pairingExpiresAt = status?.pairing?.expiresAt;
  const pairingShortCode = status?.pairing?.shortCode;
  useEffect(() => {
    if (!isRunning || (!pairingExpiresAt && !pairingShortCode)) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [isRunning, pairingExpiresAt, pairingShortCode]);

  const effectiveIp = selectedIp || status?.selectedIp || '';
  const selectedIface = (status?.lanInterfaces || []).find((ni) => ni.ip === effectiveIp);
  const isSelectedVirtual = Boolean(selectedIface?.virtual);

  useEffect(() => {
    if (isSelectedVirtual) {
      setNicOpen(true);
    }
  }, [isSelectedVirtual]);

  const remainSec = status?.pairing ? Math.max(0, Math.ceil((status.pairing.expiresAt - nowMs) / 1000)) : 0;

  const refreshForIp = async (ip: string) => {
    setSelectedIp(ip);
    try {
      const next = await adminGet<CompanionStatus>(
        `/api/admin/companion/status?ip=${encodeURIComponent(ip)}`,
      );
      onStatusChange(next);
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    }
  };

  const toggleCompanion = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const endpoint = status?.running ? '/api/admin/companion/stop' : '/api/admin/companion/start';
      const next = await adminPost<CompanionStatus>(endpoint, { ip: selectedIp });
      onStatusChange(next);
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const refreshPairing = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const next = await adminPost<CompanionStatus>('/api/admin/companion/refresh-pairing', {
        ip: selectedIp,
      });
      onStatusChange(next);
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const revokeAll = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const preferred = selectedIp;
      let next = await adminPost<CompanionStatus>('/api/admin/companion/revoke-all', { ip: preferred });
      if (
        preferred &&
        next.selectedIp !== preferred &&
        (next.lanInterfaces || []).some((ni) => ni.ip === preferred)
      ) {
        next = await adminGet<CompanionStatus>(
          `/api/admin/companion/status?ip=${encodeURIComponent(preferred)}`,
        );
      }
      onStatusChange(next);
      setMsg({ kind: 'ok', text: t('compAdmin.revokedMsg') });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  return (
    <div class="stack">
      <div class="card row between">
        <div style={{ flex: '1 1 320px' }}>
          <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('compAdmin.title') : t('compAdmin.simpleTitle')}</h2>
          <div class="small muted">{isPro ? t('compAdmin.desc') : t('compAdmin.simpleDesc')}</div>
        </div>
        <div class="row">
          <span class={status?.running ? 'badge ok' : 'badge'}>
            {status?.running ? t('compAdmin.running', { port: status.port }) : t('compAdmin.stopped')}
          </span>
          <button
            type="button"
            class={status?.running ? 'danger' : 'primary'}
            onClick={() => void toggleCompanion()}
            disabled={busy}
          >
            {status?.running
              ? isPro
                ? t('compAdmin.btnStop')
                : t('compAdmin.simpleBtnStop')
              : isPro
                ? t('compAdmin.btnStart')
                : t('compAdmin.simpleBtnStart')}
          </button>
        </div>
      </div>

      {msg && (
        <div
          class={msg.kind === 'err' ? 'banner err' : 'banner ok'}
          role={msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={msg.kind === 'err' ? undefined : 'polite'}
        >
          {msg.text}
        </div>
      )}

      {!status?.running && (
        <CompanionShowcaseCard isPro={isPro} busy={busy} onStart={() => void toggleCompanion()} />
      )}

      {status?.running && (
        <CompanionActiveCard
          status={status}
          isPro={isPro}
          busy={busy}
          remainSec={remainSec}
          effectiveIp={effectiveIp}
          selectedIface={selectedIface}
          nicOpen={nicOpen}
          onNicOpenChange={setNicOpen}
          onRefreshForIp={(ip) => void refreshForIp(ip)}
          onRefreshPairing={() => void refreshPairing()}
          onRevokeAll={() => void revokeAll()}
        />
      )}
    </div>
  );
}
