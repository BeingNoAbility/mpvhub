import { useEffect, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { useI18n } from '../i18n';

interface DoctorFinding {
  id: string;
  severity: 'error' | 'warning' | 'info';
  title: string;
  detail: string;
  source?: string;
  ignored?: boolean;
  fixSummary?: string;
  fixOptions?: Record<string, string>;
}

interface DoctorReport {
  configDir: string;
  mpvVersion?: string;
  errorCount: number;
  warningCount: number;
  infoCount: number;
  findings: DoctorFinding[];
  installedScripts?: string[];
}

export default function DoctorPanel({
  onProposeFix,
}: {
  onProposeFix: (opts: Record<string, string>, reason: string) => void;
}) {
  const { t } = useI18n();
  const [report, setReport] = useState<DoctorReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [showIgnored, setShowIgnored] = useState(false);
  const [err, setErr] = useState('');

  const refresh = async () => {
    setLoading(true);
    setErr('');
    try {
      const data = await adminGet<DoctorReport>('/api/admin/doctor');
      setReport(data);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void refresh();
  }, []);

  const toggleIgnore = async (id: string, ignored: boolean) => {
    try {
      const next = await adminPost<DoctorReport>('/api/admin/doctor/ignore', { id, ignored });
      setReport(next);
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  if (loading) return <div class="card muted">{t('doctor.loading')}</div>;
  if (err) return <div class="card banner err">{err}</div>;
  if (!report) return null;

  const visible = (report.findings || []).filter((f) => showIgnored || !f.ignored);
  const ignoredCount = (report.findings || []).filter((f) => f.ignored).length;

  return (
    <div class="stack">
      <div class="card row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>{t('doctor.title')}</h2>
          <div class="small muted">
            {t('doctor.subtitle', { dir: report.configDir || '(?)', ver: report.mpvVersion || t('doctor.notDetected') })}
          </div>
        </div>
        <div class="row">
          <span class={report.errorCount > 0 ? 'badge err' : 'badge ok'}>{t('doctor.errors', { count: report.errorCount })}</span>
          <span class={report.warningCount > 0 ? 'badge warn' : 'badge'}>{t('doctor.warnings', { count: report.warningCount })}</span>
          <span class="badge">{t('doctor.infos', { count: report.infoCount })}</span>
          <button onClick={() => void refresh()}>{t('doctor.rescan')}</button>
        </div>
      </div>

      {report.installedScripts && report.installedScripts.length > 0 && (
        <div class="card row small">
          <span class="muted">{t('doctor.detectedScripts')}</span>
          {report.installedScripts.map((s) => (
            <span key={s} class="badge">{s}</span>
          ))}
        </div>
      )}

      <div class="row between small">
        <span class="muted">{t('doctor.summaryCount', { count: visible.length })}</span>
        {ignoredCount > 0 && (
          <label class="row">
            <input type="checkbox" checked={showIgnored} onChange={(e) => setShowIgnored((e.target as HTMLInputElement).checked)} />
            <span>{t('doctor.showIgnored', { count: ignoredCount })}</span>
          </label>
        )}
      </div>

      {visible.length === 0 ? (
        <div class="card badge ok" style={{ padding: '16px', justifyContent: 'center' }}>
          {t('doctor.healthy')}
        </div>
      ) : (
        visible.map((f) => (
          <div key={f.id} class="card stack" style={{ gap: '8px', opacity: f.ignored ? 0.65 : 1 }}>
            <div class="row between">
              <div class="row">
                <span class={f.severity === 'error' ? 'badge err' : f.severity === 'warning' ? 'badge warn' : 'badge'}>
                  {f.severity === 'error' ? t('doctor.sevError') : f.severity === 'warning' ? t('doctor.sevWarning') : t('doctor.sevInfo')}
                </span>
                <strong>{f.title}</strong>
                {f.source && <span class="badge small">{f.source}</span>}
              </div>
              <div class="row">
                {f.fixOptions && Object.keys(f.fixOptions).length > 0 && (
                  <button
                    class="primary"
                    onClick={() => onProposeFix(f.fixOptions!, `doctor-fix:${f.id}`)}
                  >
                    {t('doctor.proposeFix')}
                  </button>
                )}
                <button onClick={() => void toggleIgnore(f.id, !f.ignored)}>
                  {f.ignored ? t('doctor.unignore') : t('doctor.ignore')}
                </button>
              </div>
            </div>
            <div class="small muted">{f.detail}</div>
            {f.fixSummary && <div class="small">{t('doctor.fixPlan')} <code>{f.fixSummary}</code></div>}
          </div>
        ))
      )}
    </div>
  );
}
