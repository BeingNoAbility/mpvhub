import { useEffect, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';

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

  if (loading) return <div class="card muted">正在执行只读 Config Doctor 体检（零写盘）...</div>;
  if (err) return <div class="card banner err">{err}</div>;
  if (!report) return null;

  const visible = (report.findings || []).filter((f) => showIgnored || !f.ignored);
  const ignoredCount = (report.findings || []).filter((f) => f.ignored).length;

  return (
    <div class="stack">
      <div class="card row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>Config Doctor 只读配置体检</h2>
          <div class="small muted">
            零写入扫描 <code>{report.configDir || '(未定位)'}</code> · mpv {report.mpvVersion || '未检测到'}
          </div>
        </div>
        <div class="row">
          <span class={report.errorCount > 0 ? 'badge err' : 'badge ok'}>错误 {report.errorCount}</span>
          <span class={report.warningCount > 0 ? 'badge warn' : 'badge'}>警告 {report.warningCount}</span>
          <span class="badge">建议 {report.infoCount}</span>
          <button onClick={() => void refresh()}>重新体检</button>
        </div>
      </div>

      {report.installedScripts && report.installedScripts.length > 0 && (
        <div class="card row small">
          <span class="muted">已扫描到 scripts/ 目录项：</span>
          {report.installedScripts.map((s) => (
            <span key={s} class="badge">{s}</span>
          ))}
        </div>
      )}

      <div class="row between small">
        <span class="muted">共 {visible.length} 项待关注（所有修复均先经 Diff 预览与实机 Dry-run 校验）</span>
        {ignoredCount > 0 && (
          <label class="row">
            <input type="checkbox" checked={showIgnored} onChange={(e) => setShowIgnored((e.target as HTMLInputElement).checked)} />
            <span>显示已忽略项 ({ignoredCount})</span>
          </label>
        )}
      </div>

      {visible.length === 0 ? (
        <div class="card badge ok" style={{ padding: '16px', justifyContent: 'center' }}>
          当前 mpv 配置健康，未发现异常项！
        </div>
      ) : (
        visible.map((f) => (
          <div key={f.id} class="card stack" style={{ gap: '8px', opacity: f.ignored ? 0.65 : 1 }}>
            <div class="row between">
              <div class="row">
                <span class={f.severity === 'error' ? 'badge err' : f.severity === 'warning' ? 'badge warn' : 'badge'}>
                  {f.severity === 'error' ? '错误' : f.severity === 'warning' ? '警告' : '建议'}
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
                    带入修复并预览 Diff
                  </button>
                )}
                <button onClick={() => void toggleIgnore(f.id, !f.ignored)}>
                  {f.ignored ? '取消忽略' : '忽略此项'}
                </button>
              </div>
            </div>
            <div class="small muted">{f.detail}</div>
            {f.fixSummary && <div class="small">修复方案：<code>{f.fixSummary}</code></div>}
          </div>
        ))
      )}
    </div>
  );
}
