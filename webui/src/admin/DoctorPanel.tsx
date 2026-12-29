import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { isZhLocale, type MessageKey, useI18n } from '../i18n';
import { adminGet, adminPost } from './api';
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
  mpvFound?: boolean;
  errorCount: number;
  warningCount: number;
  infoCount: number;
  findings: DoctorFinding[];
  installedScripts?: string[];
}

async function copyReportText(text: string): Promise<void> {
  const copyFallback = () => {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  };
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      /* fall through */
    }
  }
  copyFallback();
}

function resolveFindingDisplay(
  f: DoctorFinding,
  isPro: boolean,
  isZh: boolean,
  t: (key: MessageKey) => string,
) {
  const code = f.ruleCode || f.id;
  const useFriendlyRule = !isPro && SIMPLE_RULE_CODES.has(code);
  const title = useFriendlyRule
    ? t(`doctor.rule.${code}.title` as MessageKey)
    : isZh
      ? f.title
      : f.titleEn || f.title;
  const detail = useFriendlyRule
    ? t(`doctor.rule.${code}.detail` as MessageKey)
    : isZh
      ? f.detail
      : f.detailEn || f.detail;
  const fixOpts = f.fixOptions && Object.keys(f.fixOptions).length > 0 ? f.fixOptions : undefined;
  const hasFix = Boolean(fixOpts || f.fixSummary || f.fixSummaryEn);
  const fixSummary = !hasFix
    ? undefined
    : !isPro && SIMPLE_RULE_FIX_CODES.has(code)
      ? t(`doctor.rule.${code}.fix` as MessageKey)
      : isZh
        ? f.fixSummary
        : f.fixSummaryEn || f.fixSummary;
  const showSource = Boolean(f.source && (isPro || code === 'dryrun-issue'));
  return { useFriendlyRule, title, detail, fixOpts, fixSummary, showSource };
}

function DoctorFindingCard({
  finding: f,
  isPro,
  isZh,
  onProposeFix,
  onToggleIgnore,
}: {
  finding: DoctorFinding;
  isPro: boolean;
  isZh: boolean;
  onProposeFix: (opts: Record<string, string>, reason: string) => void;
  onToggleIgnore: (id: string, ignored: boolean) => void;
}) {
  const { t } = useI18n();
  const { useFriendlyRule, title, detail, fixOpts, fixSummary, showSource } = resolveFindingDisplay(
    f,
    isPro,
    isZh,
    t,
  );
  const sevClass =
    f.severity === 'error' ? 'badge err' : f.severity === 'warning' ? 'badge warn' : 'badge accent';
  const sevLabel =
    f.severity === 'error'
      ? t('doctor.sevError')
      : f.severity === 'warning'
        ? t('doctor.sevWarning')
        : t('doctor.sevInfo');

  return (
    <div class="card stack" style={{ gap: '8px', opacity: f.ignored ? 0.65 : 1 }}>
      <div class="row between">
        <div class="row">
          <span class={sevClass}>{sevLabel}</span>
          <strong>{title}</strong>
          {showSource && <span class="badge">{f.source}</span>}
        </div>
        <div class="row">
          {fixOpts && (
            <button type="button" class="primary" onClick={() => onProposeFix(fixOpts, `doctor-fix:${f.id}`)}>
              {isPro ? t('doctor.proposeFix') : t('doctor.simpleProposeFix')}
            </button>
          )}
          <button type="button" class="ghost small" onClick={() => onToggleIgnore(f.id, !f.ignored)}>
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
}

function mergeFixableOptions(findings: DoctorFinding[]): Record<string, string> {
  const merged: Record<string, string> = {};
  const sorted = [...findings].sort(
    (a, b) => (SEVERITY_ORDER[a.severity] ?? 0) - (SEVERITY_ORDER[b.severity] ?? 0),
  );
  for (const f of sorted) Object.assign(merged, f.fixOptions);
  return merged;
}

function DoctorHeaderCard({
  report,
  isPro,
  copyingReport,
  onCopyReport,
  onRefresh,
}: {
  report: DoctorReport;
  isPro: boolean;
  copyingReport: boolean;
  onCopyReport: () => void;
  onRefresh: () => void;
}) {
  const { t } = useI18n();
  const resolvedVer =
    report.mpvVersion?.trim() || (report.mpvFound ? t('doctor.detected') : t('doctor.notDetected'));
  return (
    <div class="card row between">
      <div>
        <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('doctor.title') : t('doctor.simpleTitle')}</h2>
        <div class="small muted">
          {isPro
            ? t('doctor.subtitle', {
                dir: report.configDir || '(?)',
                ver: resolvedVer,
              })
            : t('doctor.simpleSubtitle')}
        </div>
      </div>
      <div class="row">
        <span class={report.errorCount > 0 ? 'badge err' : 'badge ok'}>
          {t('doctor.errors', { count: report.errorCount })}
        </span>
        <span class={report.warningCount > 0 ? 'badge warn' : 'badge'}>
          {t('doctor.warnings', { count: report.warningCount })}
        </span>
        <span class="badge">{t('doctor.infos', { count: report.infoCount })}</span>
        <button type="button" disabled={copyingReport} onClick={onCopyReport}>
          {copyingReport ? t('common.working') : t('doctor.copyReportBtn')}
        </button>
        <button type="button" onClick={onRefresh}>
          {t('doctor.rescan')}
        </button>
      </div>
    </div>
  );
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
  const [loadErr, setLoadErr] = useState('');
  const [actionErr, setActionErr] = useState<{ text: string; retry?: () => void } | null>(null);
  const [statusMsg, setStatusMsg] = useState('');
  const [copyingReport, setCopyingReport] = useState(false);

  const reqSeqRef = useRef(0);
  const hasReportRef = useRef(false);
  hasReportRef.current = report !== null;
  const lastLocaleRef = useRef(locale);

  const refresh = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    if (!hasReportRef.current) setLoading(true);
    setLoadErr('');
    setActionErr(null);
    setStatusMsg('');
    try {
      const data = await adminGet<DoctorReport>('/api/admin/doctor');
      if (seq !== reqSeqRef.current) return;
      setReport(data);
    } catch (e) {
      if (seq !== reqSeqRef.current) return;
      const msg = (e as Error).message;
      if (hasReportRef.current) setActionErr({ text: msg, retry: () => void refresh() });
      else setLoadErr(msg);
    } finally {
      if (seq === reqSeqRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    lastLocaleRef.current = locale;
    void refresh();
  }, [locale, refresh]);

  const toggleIgnore = async (id: string, ignored: boolean) => {
    setActionErr(null);
    try {
      const next = await adminPost<DoctorReport>('/api/admin/doctor/ignore', { id, ignored });
      setReport(next);
    } catch (e) {
      setActionErr({ text: (e as Error).message, retry: () => void toggleIgnore(id, ignored) });
    }
  };

  const copyDiagnosticReport = async () => {
    if (copyingReport) return;
    setCopyingReport(true);
    setActionErr(null);
    setStatusMsg('');
    try {
      const redacted = await adminGet<DoctorReport>('/api/admin/doctor?redact=1');
      await copyReportText(JSON.stringify(redacted, null, 2));
      setStatusMsg(t('doctor.copyReportOk'));
    } catch (e) {
      setActionErr({
        text: t('doctor.copyReportErr', { msg: (e as Error).message }),
        retry: () => void copyDiagnosticReport(),
      });
    } finally {
      setCopyingReport(false);
    }
  };

  if (loading && !report) return <div class="card muted">{t('doctor.loading')}</div>;
  if (!report && loadErr) {
    return (
      <div class="card banner err row between" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <span>{loadErr}</span>
        <button type="button" onClick={() => void refresh()}>
          {t('common.retry')}
        </button>
      </div>
    );
  }
  if (!report) return null;

  const isZh = isZhLocale(locale);
  const visible = (report.findings || []).filter((f) => showIgnored || !f.ignored);
  const ignoredCount = (report.findings || []).filter((f) => f.ignored).length;
  const fixableFindings = visible.filter(
    (f) => !f.ignored && f.fixOptions && Object.keys(f.fixOptions).length > 0,
  );
  const mergedFixOptions = mergeFixableOptions(fixableFindings);

  return (
    <div class="stack">
      <DoctorHeaderCard
        report={report}
        isPro={isPro}
        copyingReport={copyingReport}
        onCopyReport={() => void copyDiagnosticReport()}
        onRefresh={() => void refresh()}
      />

      {statusMsg && (
        <div
          class="banner ok row between small"
          role="status"
          aria-live="polite"
          style={{ flexWrap: 'wrap', gap: '8px' }}
        >
          <span>{statusMsg}</span>
          <button type="button" class="ghost small" onClick={() => setStatusMsg('')}>
            {t('common.close')}
          </button>
        </div>
      )}

      {actionErr && (
        <div class="banner err row between small" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
          <span>{actionErr.text}</span>
          <div class="row" style={{ gap: '6px' }}>
            {actionErr.retry && (
              <button type="button" onClick={actionErr.retry}>
                {t('common.retry')}
              </button>
            )}
            <button type="button" class="ghost small" onClick={() => setActionErr(null)}>
              {t('common.close')}
            </button>
          </div>
        </div>
      )}

      {isPro && report.installedScripts && report.installedScripts.length > 0 && (
        <div class="card row small">
          <span class="muted">{t('doctor.detectedScripts')}</span>
          {report.installedScripts.map((s) => (
            <span key={s} class="badge">
              {s}
            </span>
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
          {ignoredCount > 0 && (
            <label class="row">
              <input
                type="checkbox"
                checked={showIgnored}
                onChange={(e) => setShowIgnored((e.target as HTMLInputElement).checked)}
              />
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
        <div
          class="card banner ok"
          role="status"
          aria-live="polite"
          style={{ textAlign: 'center', padding: '22px' }}
        >
          {isPro ? t('doctor.healthy') : t('doctor.simpleHealthy')}
        </div>
      ) : (
        visible.map((f) => (
          <DoctorFindingCard
            key={f.id}
            finding={f}
            isPro={isPro}
            isZh={isZh}
            onProposeFix={onProposeFix}
            onToggleIgnore={(id, ignored) => void toggleIgnore(id, ignored)}
          />
        ))
      )}
    </div>
  );
}
