import { type MessageKey, type TemplateVars, useI18n } from '../../i18n';
import { isDefaultOnlyOverride, sourceLabelKey } from './inputConfHelpers';
import type { ConflictItem, ConflictSource } from './inputConfTypes';

export interface ConflictSummaryDisclosureProps {
  conflicts: ConflictItem[];
}

function compactCommand(cmd: string, maxLen = 52): string {
  const clean = cmd.replace(/\s+/g, ' ').trim();
  if (!clean) return '';
  return clean.length > maxLen ? `${clean.slice(0, maxLen - 1)}…` : clean;
}

function formatOwnerWithLine(s: ConflictSource): string {
  if (!s.lineNo) return s.owner;
  if (s.owner.includes(`L${s.lineNo}`)) return s.owner;
  return `${s.owner} L${s.lineNo}`;
}

function formatOverriddenSource(
  s: ConflictSource,
  winnerOwner: string,
  t: (key: MessageKey, vars?: TemplateVars) => string,
): string {
  if (s.source === 'mpv-default') {
    const label = t('inputconf.srcDefault');
    const cmd = compactCommand(s.command || '', 44);
    return cmd ? t('inputconf.conflictItemDetail', { label, detail: cmd }) : label;
  }
  const showLine = s.source === 'user-input-conf' || (Boolean(s.lineNo) && s.owner === winnerOwner);
  const label = showLine ? formatOwnerWithLine(s) : s.owner;
  return t('inputconf.conflictItemDetail', { label, detail: t(sourceLabelKey(s.source)) });
}

function ConflictRow({
  item,
  t,
}: {
  item: ConflictItem;
  t: (key: MessageKey, vars?: TemplateVars) => string;
}) {
  const keyText = item.section ? `{${item.section}} ${item.normKey}` : item.normKey;
  const winnerOwner = formatOwnerWithLine(item.winner);
  const winnerCmd = compactCommand(item.winner.command || '');
  const overridden = (item.sources || []).filter((s) => !s.wins);
  const overriddenText = overridden.map((s) => formatOverriddenSource(s, item.winner.owner, t)).join(' · ');

  return (
    <div class="card inset stack ic-conflict-row">
      <div class="row between" style={{ gap: '8px' }}>
        <div class="row" style={{ gap: '6px', minWidth: 0 }}>
          <code class="ic-conflict-key">{keyText}</code>
          {winnerCmd && (
            <code class="ic-conflict-cmd" title={item.winner.command}>
              {winnerCmd}
            </code>
          )}
        </div>
        <span class="badge ok">
          {t('inputconf.conflictWinner', {
            owner: winnerOwner,
            source: t(sourceLabelKey(item.winner.source)),
          })}
        </span>
      </div>
      {overriddenText && (
        <div class="muted">{t('inputconf.conflictOverrides', { targets: overriddenText })}</div>
      )}
    </div>
  );
}

export function ConflictSummaryDisclosure({ conflicts }: ConflictSummaryDisclosureProps) {
  const { t } = useI18n();
  if (conflicts.length === 0) return null;

  const realConflicts = conflicts.filter((c) => !isDefaultOnlyOverride(c));
  const defaultOverrides = conflicts.filter((c) => isDefaultOnlyOverride(c));
  const hasReal = realConflicts.length > 0;
  const hasDefault = defaultOverrides.length > 0;
  const hasBoth = hasReal && hasDefault;

  const summaryText = hasBoth
    ? t('inputconf.conflictSummaryMixed', {
        conflicts: realConflicts.length,
        overrides: defaultOverrides.length,
      })
    : hasReal
      ? t('inputconf.conflictSummary', { count: realConflicts.length })
      : t('inputconf.conflictSummaryDefaultOnly', { count: defaultOverrides.length });

  return (
    <details class={`card disclosure ic-conflict-disclosure${hasReal ? ' has-real' : ''}`}>
      <summary>{summaryText}</summary>
      <div class="stack small" style={{ gap: '10px', marginTop: '10px' }}>
        {hasReal && (
          <div class="stack" style={{ gap: '6px' }}>
            {hasBoth && (
              <div>
                <span class="badge warn">
                  {t('inputconf.conflictGroupReal', { count: realConflicts.length })}
                </span>
              </div>
            )}
            {realConflicts.map((c) => (
              <ConflictRow key={`real-${c.section || ''}-${c.normKey}`} item={c} t={t} />
            ))}
          </div>
        )}
        {hasDefault && (
          <div class="stack" style={{ gap: '6px' }}>
            {hasBoth && (
              <div>
                <span class="badge">
                  {t('inputconf.conflictGroupDefault', { count: defaultOverrides.length })}
                </span>
              </div>
            )}
            <div class="muted">{t('inputconf.conflictDefaultNote')}</div>
            {defaultOverrides.map((c) => (
              <ConflictRow key={`def-${c.section || ''}-${c.normKey}`} item={c} t={t} />
            ))}
          </div>
        )}
      </div>
    </details>
  );
}
