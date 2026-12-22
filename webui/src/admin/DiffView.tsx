import { useI18n } from '../i18n';

export function DiffView({ diff, title }: { diff: string; title?: string }) {
  const { t } = useI18n();
  if (!diff || !diff.trim()) {
    return <div class="small muted">{title ? `${title}: ${t('common.noChanges')}` : t('common.noChanges')}</div>;
  }
  const lines = diff.replace(/\r\n/g, '\n').split('\n');
  return (
    <div class="stack" style={{ gap: '4px' }}>
      {title && <div class="small"><strong>{title}</strong></div>}
      <pre
        class="small"
        style={{
          margin: 0,
          background: '#0b0e14',
          border: '1px solid var(--border)',
          borderRadius: '8px',
          padding: '8px 10px',
          overflow: 'auto',
          maxHeight: '240px',
          lineHeight: 1.45,
          fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
        }}
      >
        {lines.map((line, i) => {
          let bg = 'transparent';
          let color = 'var(--text)';
          if (line.startsWith('+++') || line.startsWith('---')) {
            color = 'var(--muted)';
          } else if (line.startsWith('@@')) {
            bg = 'rgba(95, 168, 255, 0.12)';
            color = 'var(--accent)';
          } else if (line.startsWith('+')) {
            bg = 'rgba(60, 208, 112, 0.14)';
            color = '#7ef2a6';
          } else if (line.startsWith('-')) {
            bg = 'rgba(255, 107, 107, 0.14)';
            color = '#ff9c9c';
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
