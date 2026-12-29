import { useI18n } from '../i18n';

export function DiffView({ diff, title }: { diff: string; title?: string }) {
  const { t } = useI18n();
  if (!diff?.trim()) {
    return (
      <div class="small muted">{title ? `${title}: ${t('common.noChanges')}` : t('common.noChanges')}</div>
    );
  }
  const lines = diff.replace(/\r\n/g, '\n').split('\n');
  return (
    <div class="stack" style={{ gap: '4px' }}>
      {title && (
        <div class="small">
          <strong>{title}</strong>
        </div>
      )}
      <pre
        class="small"
        style={{
          margin: 0,
          background: 'var(--diff-bg)',
          border: '1px solid var(--border)',
          borderRadius: '10px',
          padding: '9px 11px',
          overflow: 'auto',
          maxHeight: '240px',
          lineHeight: 1.48,
          fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
        }}
      >
        {lines.map((line, i) => {
          let bg = 'transparent';
          let color = 'var(--text)';
          if (line.startsWith('+++') || line.startsWith('---')) {
            color = 'var(--muted)';
          } else if (line.startsWith('@@')) {
            bg = 'var(--accent-bg)';
            color = 'var(--accent-soft)';
          } else if (line.startsWith('+')) {
            bg = 'var(--diff-add-bg)';
            color = 'var(--diff-add-fg)';
          } else if (line.startsWith('-')) {
            bg = 'var(--diff-del-bg)';
            color = 'var(--diff-del-fg)';
          }
          return (
            <div key={i} style={{ background: bg, color, padding: '0 4px', whiteSpace: 'pre' }}>
              {line || ' '}
            </div>
          );
        })}
      </pre>
    </div>
  );
}
