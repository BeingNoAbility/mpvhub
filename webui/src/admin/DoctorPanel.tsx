import { useEffect, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { useI18n, type MessageKey } from '../i18n';
import { useUiMode } from './uiMode';

const SIMPLE_RULE_CODES = new Set([
  'mpv-not-found',
  'macos-iina-hint',
  'linux-flatpak-mpv-hint',
  'deprecated-gpu-hq',
  'dual-osc-conflict',
  'sub-ass-override-destructive',
  'gpu-next-opengl-pbo',
  'hwdec-vf-copy-needed',
  'hwdec-disabled',
  'windows-cjk-sub-font',
  'tip-keep-open',
  'readonly-nix-symlink',
]);

const SIMPLE_RULE_FIX_CODES = new Set([
  'deprecated-gpu-hq',
  'dual-osc-conflict',
  'sub-ass-override-destructive',
  'hwdec-vf-copy-needed',
  'hwdec-disabled',
  'windows-cjk-sub-font',
  'tip-keep-open',
]);

interface DoctorFinding {
  id: string;
  ruleCode?: string;
  severity: 'error' | 'warning' | 'info';
  title: string;
  titleEn?: string;
  detail: string;
  detailEn?: string;
  source?: string;
  ignored?: boolean;
  fixSummary?: string;
  fixSummaryEn?: string;
  fixOptions?: Record<string, string>;
  fixShadowedBy?: string;
}

const SEVERITY_ORDER: Record<DoctorFinding['severity'], number> = {
  info: 0,
  warning: 1,
  error: 2,
};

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
  const { t, locale } = useI18n();
  const { isPro } = useUiMode();
  const [report, setReport] = useState<DoctorReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [showIgnored, setShowIgnored] = useState(false);
  const [err, setErr] = useState('');

  const reqSeqRef = useRef(0);

  const refresh = async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    setErr('');
    try {
      const data = await adminGet<DoctorReport>('/api/admin/doctor');
      if (seq !== reqSeqRef.current) return;
      setReport(data);
    } catch (e) {
      if (seq !== reqSeqRef.current) return;
      setErr((e as Error).message);
    } finally {
      if (seq === reqSeqRef.current) setLoading(false);
    }
  };

  useEffect(() => {
    void refresh();
  }, [locale]);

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

  const visible = (report.findings || []).filter((f) => (isPro && showIgnored) || !f.ignored);
  const ignoredCount = (report.findings || []).filter((f) => f.ignored).length;
  const fixableFindings = visible.filter((f) => !f.ignored && f.fixOptions && Object.keys(f.fixOptions).length > 0);
  const mergedFixOptions: Record<string, string> = {};
  const sortedFixable = [...fixableFindings].sort(
    (a, b) => (SEVERITY_ORDER[a.severity] ?? 0) - (SEVERITY_ORDER[b.severity] ?? 0),
  );
  for (const f of sortedFixable) {
    Object.assign(mergedFixOptions, f.fixOptions);
  }

  return (
    <div class="stack">
      <div class="card row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('doctor.title') : t('doctor.simpleTitle')}</h2>
          <div class="small muted">
            {isPro
              ? t('doctor.subtitle', { dir: report.configDir || '(?)', ver: report.mpvVersion || t('doctor.notDetected') })
              : t('doctor.simpleSubtitle')}
          </div>
        </div>
        <div class="row">
          <span class={report.errorCount > 0 ? 'badge err' : 'badge ok'}>{t('doctor.errors', { count: report.errorCount })}</span>
          <span class={report.warningCount > 0 ? 'badge warn' : 'badge'}>{t('doctor.warnings', { count: report.warningCount })}</span>
          <span class="badge">{t('doctor.infos', { count: report.infoCount })}</span>
          <button onClick={() => void refresh()}>{t('doctor.rescan')}</button>
        </div>
      </div>

      {isPro && report.installedScripts && report.installedScripts.length > 0 && (
        <div class="card row small">
          <span class="muted">{t('doctor.detectedScripts')}</span>
          {report.installedScripts.map((s) => (
            <span key={s} class="badge">{s}</span>
          ))}
        </div>
      )}

      <div class="row between small" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <span class="muted">
          {isPro
            ? t('doctor.summaryCount', { count: visible.length })
            : t('doctor.simpleSummaryCount', { count: visible.length })}
        </span>
        <div class="row" style={{ gap: '8px' }}>
          {isPro && ignoredCount > 0 && (
            <label class="row">
              <input type="checkbox" checked={showIgnored} onChange={(e) => setShowIgnored((e.target as HTMLInputElement).checked)} />
              <span>{t('doctor.showIgnored', { count: ignoredCount })}</span>
            </label>
          )}
          {fixableFindings.length >= 2 && (
            <button
              type="button"
              class="primary"
              onClick={() => onProposeFix(mergedFixOptions, 'doctor-fix-all')}
            >
              {isPro
                ? t('doctor.fixAllBtn', { count: fixableFindings.length })
                : t('doctor.simpleFixAllBtn', { count: fixableFindings.length })}
            </button>
          )}
        </div>
      </div>

      {visible.length === 0 ? (
        <div class="card banner ok" style={{ textAlign: 'center', padding: '22px' }}>
          {isPro ? t('doctor.healthy') : t('doctor.simpleHealthy')}
        </div>
      ) : (
        visible.map((f) => {
          const code = f.ruleCode || f.id;
          const useFriendlyRule = !isPro && SIMPLE_RULE_CODES.has(code);
          const title = useFriendlyRule
            ? t(`doctor.rule.${code}.title` as MessageKey)
            : (locale === 'en' ? (f.titleEn || f.title) : f.title);
          const detail = useFriendlyRule
            ? t(`doctor.rule.${code}.detail` as MessageKey)
            : (locale === 'en' ? (f.detailEn || f.detail) : f.detail);
          const hasFix = Boolean(
            (f.fixOptions && Object.keys(f.fixOptions).length > 0) || f.fixSummary || f.fixSummaryEn,
          );
          const fixSummary = !hasFix
            ? undefined
            : (!isPro && SIMPLE_RULE_FIX_CODES.has(code))
              ? t(`doctor.rule.${code}.fix` as MessageKey)
              : (locale === 'en' ? (f.fixSummaryEn || f.fixSummary) : f.fixSummary);
          return (
            <div key={f.id} class="card stack" style={{ gap: '8px', opacity: f.ignored ? 0.65 : 1 }}>
              <div class="row between">
                <div class="row">
                  <span class={f.severity === 'error' ? 'badge err' : f.severity === 'warning' ? 'badge warn' : 'badge accent'}>
                    {f.severity === 'error' ? t('doctor.sevError') : f.severity === 'warning' ? t('doctor.sevWarning') : t('doctor.sevInfo')}
                  </span>
                  <strong>{title}</strong>
                  {isPro && f.source && <span class="badge">{f.source}</span>}
                </div>
                <div class="row">
                  {f.fixOptions && Object.keys(f.fixOptions).length > 0 && (
                    <button
                      type="button"
                      class="primary"
                      onClick={() => onProposeFix(f.fixOptions!, `doctor-fix:${f.id}`)}
                    >
                      {isPro ? t('doctor.proposeFix') : t('doctor.simpleProposeFix')}
                    </button>
                  )}
                  <button type="button" class="ghost small" onClick={() => void toggleIgnore(f.id, !f.ignored)}>
                    {f.ignored ? t('doctor.unignore') : t('doctor.ignore')}
                  </button>
                </div>
              </div>
              <div class="small muted">{detail}</div>
              {useFriendlyRule && f.fixShadowedBy && (
                <div class="small" style={{ color: 'var(--warn-text)' }}>
                  {t('doctor.simpleShadowedHint', { loc: f.fixShadowedBy })}
                </div>
              )}
              {fixSummary && (
                <div class="small">
                  <span class="muted">{isPro ? t('doctor.fixPlan') : t('doctor.simpleFixPlan')}</span>{' '}
                  {isPro ? <code>{fixSummary}</code> : <span>{fixSummary}</span>}
                </div>
              )}
            </div>
          );
        })
      )}
    </div>
  );
}
