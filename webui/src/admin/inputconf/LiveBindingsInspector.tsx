import { useCallback, useEffect, useMemo, useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { IconRefresh } from '../../shared/Icons';
import type { PublicInstance } from '../../shared/types';
import { fetchLiveInputBindings } from './inputConfApi';
import type { AttachedWindowInfo, LiveBindingsResp } from './inputConfTypes';

export interface LiveBindingsInspectorProps {
  attachedWindows?: AttachedWindowInfo[];
  instances: PublicInstance[];
}

interface WindowOption {
  id: string;
  label: string;
}

export function LiveBindingsInspector({ attachedWindows, instances }: LiveBindingsInspectorProps) {
  const { t } = useI18n();
  const windowOptions = useMemo<WindowOption[]>(() => {
    const src = attachedWindows && attachedWindows.length > 0 ? attachedWindows : instances;
    return src
      .map((w) => {
        const id = ('windowId' in w && w.windowId) || w.instanceId || '';
        const name = w.displayName || w.mediaTitle || id;
        const pid = w.mpvPid ? ` (PID ${w.mpvPid})` : '';
        return { id, label: `${name}${pid}` };
      })
      .filter((w) => Boolean(w.id));
  }, [attachedWindows, instances]);

  const [selectedId, setSelectedId] = useState<string>(() => windowOptions[0]?.id || '');
  const [liveData, setLiveData] = useState<LiveBindingsResp | null>(null);
  const [loading, setLoading] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [filter, setFilter] = useState('');

  useEffect(() => {
    if (!selectedId && windowOptions[0]?.id) {
      setSelectedId(windowOptions[0].id);
    } else if (selectedId && windowOptions.length > 0 && !windowOptions.some((w) => w.id === selectedId)) {
      setSelectedId(windowOptions[0]?.id || '');
    }
  }, [selectedId, windowOptions]);

  const loadLive = useCallback(async (winId: string) => {
    if (!winId) {
      setLiveData(null);
      return;
    }
    setLoading(true);
    setErrMsg('');
    try {
      setLiveData(await fetchLiveInputBindings(winId));
    } catch (e) {
      setErrMsg((e as Error).message || 'live_load_failed');
      setLiveData(null);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadLive(selectedId);
  }, [selectedId, loadLive]);

  const filteredBindings = useMemo(() => {
    const list = liveData?.bindings || [];
    const q = filter.trim().toLowerCase();
    if (!q) return list;
    return list.filter((b) => {
      const cmd = (b.cmd ?? b.command ?? '').toLowerCase();
      return (
        b.key.toLowerCase().includes(q) ||
        cmd.includes(q) ||
        (b.section || '').toLowerCase().includes(q) ||
        (b.owner || '').toLowerCase().includes(q) ||
        (b.comment || '').toLowerCase().includes(q)
      );
    });
  }, [liveData, filter]);

  if (windowOptions.length === 0) {
    return <div class="card small muted">{t('inputconf.liveNoWindows')}</div>;
  }

  return (
    <section class="card stack" aria-labelledby="inputconf-live-title" style={{ gap: '12px' }}>
      <div class="row between" style={{ gap: '10px', flexWrap: 'wrap' }}>
        <h3 id="inputconf-live-title" style={{ margin: 0 }}>
          {t('inputconf.liveTitle')}
        </h3>
        <div class="row" style={{ gap: '8px' }}>
          <select
            aria-label={t('inputconf.liveWindowLabel')}
            style={{ width: 'auto', minWidth: '200px' }}
            value={selectedId}
            onChange={(e) => setSelectedId((e.target as HTMLSelectElement).value)}
          >
            {windowOptions.map((w) => (
              <option key={w.id} value={w.id}>
                {w.label}
              </option>
            ))}
          </select>
          <button type="button" disabled={loading || !selectedId} onClick={() => void loadLive(selectedId)}>
            <IconRefresh size={13} />
            <span>{t('inputconf.liveRefreshBtn')}</span>
          </button>
        </div>
      </div>

      {liveData?.customInputConf && (
        <div class="banner small" role="status">
          {t('inputconf.liveCustomConfNotice', { path: liveData.mpvInputConf || 'custom' })}
        </div>
      )}

      {errMsg && (
        <div class="banner err small" role="alert">
          {errMsg}
        </div>
      )}

      <input
        type="search"
        aria-label={t('inputconf.liveSearchPlaceholder')}
        placeholder={t('inputconf.liveSearchPlaceholder')}
        value={filter}
        onInput={(e) => setFilter((e.target as HTMLInputElement).value)}
      />

      {loading ? (
        <div class="small muted" role="status" aria-live="polite">
          {t('inputconf.liveLoading')}
        </div>
      ) : filteredBindings.length === 0 ? (
        <div class="small muted">{t('inputconf.liveEmpty')}</div>
      ) : (
        <div class="ic-table-wrap">
          <table class="ic-table" aria-label={t('inputconf.liveTitle')}>
            <thead>
              <tr>
                <th scope="col">{t('inputconf.liveColKey')}</th>
                <th scope="col">{t('inputconf.liveColCmd')}</th>
                <th scope="col">{t('inputconf.liveColSection')}</th>
                <th scope="col">{t('inputconf.liveColPriority')}</th>
                <th scope="col">{t('inputconf.liveColOwner')}</th>
                <th scope="col">{t('inputconf.liveColWeak')}</th>
              </tr>
            </thead>
            <tbody>
              {filteredBindings.map((b, idx) => {
                const cmd = b.cmd ?? b.command ?? '';
                const isWeak = Boolean(b.is_weak ?? b.isWeak);
                const prio = b.priority ?? 0;
                return (
                  <tr key={`${b.section || 'default'}-${b.key}-${idx}`}>
                    <td>
                      <code>{b.key}</code>
                    </td>
                    <td>
                      <code>{cmd}</code>
                    </td>
                    <td>{b.section || 'default'}</td>
                    <td>
                      <span class={prio >= 20 ? 'badge warn' : 'badge'}>{prio}</span>
                    </td>
                    <td class="muted">{b.owner || '—'}</td>
                    <td>
                      <span class={isWeak ? 'badge' : 'badge ok'}>
                        {isWeak ? t('inputconf.liveWeak') : t('inputconf.liveStrong')}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
