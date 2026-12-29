import { useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { IconShield } from '../../shared/Icons';
import { formatMpvKeyDisplay } from '../../shared/mpvKeys';
import { CustomBindingComposer } from './CustomBindingComposer';
import { resolveManagedKey, sourceLabelKey, type WorkingUserBinding } from './inputConfHelpers';
import type {
  ConflictItem,
  HostBridgeBinding,
  ManagedBindingItem,
  PluginBindingTarget,
} from './inputConfTypes';
import { KeyRecorderControl } from './KeyRecorderControl';
import { PluginAndBridgeBindings } from './PluginAndBridgeBindings';

export interface UserAndPluginBindingsProps {
  rows: WorkingUserBinding[];
  managedBindings: ManagedBindingItem[];
  scriptOptBindings: ManagedBindingItem[];
  hostBridgeBinding?: HostBridgeBinding | null;
  pluginTargets: PluginBindingTarget[];
  conflictsByKey: Record<string, ConflictItem>;
  query: string;
  isPro: boolean;
  busy: boolean;
  onAddBinding: (item: { key: string; command: string; section: string; comment: string }) => void;
  onUpdateRow: (
    row: WorkingUserBinding,
    patch: { key: string; command: string; section: string; comment: string },
  ) => void;
  onDeleteRow: (row: WorkingUserBinding) => void;
  onUndoRow: (row: WorkingUserBinding) => void;
  onOpenStorePkg?: (pkgId: string, tab: 'ext' | 'settings' | 'shortcuts') => void;
  onOpenSettings?: () => void;
}

export function formatBindingComment(comment: string): string {
  const trimmed = comment.trimStart();
  if (!trimmed) return '';
  if (trimmed.startsWith('!') || /^menu:/i.test(trimmed)) return `#${trimmed}`;
  return `# ${trimmed}`;
}

function UserBindingRow({
  row,
  conflict,
  isPro,
  busy,
  editing,
  recording,
  onRecordingChange,
  onToggleEdit,
  onUpdateRow,
  onDeleteRow,
  onUndoRow,
}: {
  row: WorkingUserBinding;
  conflict: ConflictItem | null;
  isPro: boolean;
  busy: boolean;
  editing: boolean;
  recording: boolean;
  onRecordingChange: (next: boolean) => void;
  onToggleEdit: () => void;
  onUpdateRow: UserAndPluginBindingsProps['onUpdateRow'];
  onDeleteRow: UserAndPluginBindingsProps['onDeleteRow'];
  onUndoRow: UserAndPluginBindingsProps['onUndoRow'];
}) {
  const { t } = useI18n();
  const isDeleted = row.pendingKind === 'deleted';
  const winner = conflict?.winner;
  const formattedComment = formatBindingComment(row.comment);
  const shadowedByUserLine = Boolean(
    winner &&
      winner.source === 'user-input-conf' &&
      winner.lineNo &&
      row.lineNo &&
      winner.lineNo !== row.lineNo,
  );
  const patch = (next: Partial<{ key: string; command: string; section: string; comment: string }>) =>
    onUpdateRow(row, {
      key: next.key ?? row.key,
      command: next.command ?? row.command,
      section: next.section ?? row.section,
      comment: next.comment ?? row.comment,
    });

  return (
    <div class={`card inset ic-row stack${isDeleted ? ' ic-row-deleted' : ''}`} style={{ gap: '8px' }}>
      <div class="row between" style={{ gap: '8px', alignItems: 'flex-start' }}>
        <div class="stack" style={{ gap: '4px', flex: '1 1 260px', minWidth: 0 }}>
          <div class="row" style={{ gap: '6px' }}>
            {row.lineNo > 0 && <span class="badge">{t('inputconf.lineBadge', { line: row.lineNo })}</span>}
            {row.section && <span class="badge">{`{${row.section}}`}</span>}
            {row.pendingKind === 'new' && <span class="badge ok">{t('inputconf.badgePendingNew')}</span>}
            {row.pendingKind === 'modified' && (
              <span class="badge accent">{t('inputconf.badgePendingEdit')}</span>
            )}
            {isDeleted && <span class="badge err">{t('inputconf.badgePendingDel')}</span>}
            {row.isHighRisk && (
              <span class="badge err">
                <IconShield size={11} />
                {t('inputconf.highRiskBadge')}
              </span>
            )}
            {!editing && (
              <code class={`badge key-pill${isDeleted ? ' ic-deleted-strike' : ''}`}>
                {formatMpvKeyDisplay(row.key)}
              </code>
            )}
          </div>
          {!editing && (
            <div class="row small" style={{ gap: '6px' }}>
              <code class={isDeleted ? 'ic-deleted-strike' : undefined} style={{ wordBreak: 'break-all' }}>
                {row.command}
              </code>
              {formattedComment && <span class="muted">{formattedComment}</span>}
            </div>
          )}
          {winner && !isDeleted && (
            <span
              class={winner.source === 'user-input-conf' && !shadowedByUserLine ? 'badge ok' : 'badge warn'}
              style={{ alignSelf: 'flex-start' }}
            >
              {shadowedByUserLine
                ? t('inputconf.conflictShadowedLine', { line: winner.lineNo ?? 0 })
                : t('inputconf.conflictWinner', {
                    owner: winner.owner,
                    source: t(sourceLabelKey(winner.source)),
                  })}
            </span>
          )}
        </div>
        <div class="row" style={{ gap: '6px', flexShrink: 0 }}>
          {!isDeleted && (
            <button type="button" class="ghost small" disabled={busy} onClick={onToggleEdit}>
              {editing ? t('inputconf.btnDone') : t('inputconf.btnEdit')}
            </button>
          )}
          {row.pendingKind !== 'none' && (
            <button type="button" class="ghost small" disabled={busy} onClick={() => onUndoRow(row)}>
              {t('inputconf.btnUndo')}
            </button>
          )}
          {!isDeleted && (
            <button type="button" class="danger small" disabled={busy} onClick={() => onDeleteRow(row)}>
              {t('inputconf.btnDelete')}
            </button>
          )}
        </div>
      </div>

      {editing && !isDeleted && (
        <div class="ic-composer-grid">
          <KeyRecorderControl
            value={row.key}
            label={row.command}
            busy={busy}
            allowManualInput={isPro}
            recording={recording}
            onRecordingChange={onRecordingChange}
            onChange={(nextKey) => patch({ key: nextKey })}
          />
          <input
            type="text"
            aria-label={t('inputconf.composerCommand')}
            disabled={busy}
            value={row.command}
            onInput={(e) => patch({ command: (e.target as HTMLInputElement).value })}
          />
          {isPro && (
            <input
              type="text"
              aria-label={t('inputconf.composerSection')}
              disabled={busy}
              placeholder="default"
              value={row.section}
              onInput={(e) => patch({ section: (e.target as HTMLInputElement).value })}
            />
          )}
          {isPro && (
            <input
              type="text"
              aria-label={t('inputconf.composerComment')}
              disabled={busy}
              placeholder="# ..."
              value={row.comment}
              onInput={(e) => patch({ comment: (e.target as HTMLInputElement).value })}
            />
          )}
        </div>
      )}
    </div>
  );
}

export function UserAndPluginBindings(props: UserAndPluginBindingsProps) {
  const { t } = useI18n();
  const [editingId, setEditingId] = useState<string | null>(null);
  const [recordingTarget, setRecordingTarget] = useState<string | null>(null);
  const q = props.query.trim().toLowerCase();
  const matches = (fields: Array<string | undefined>) =>
    !q || fields.some((f) => (f || '').toLowerCase().includes(q));

  const filteredRows = props.rows.filter((r) => matches([r.key, r.command, r.section, r.comment]));
  const filteredManaged = props.managedBindings.filter((b) =>
    matches([b.pluginId, b.owner, resolveManagedKey(b), b.command, b.comment]),
  );
  const filteredScriptOpt = props.scriptOptBindings.filter((b) =>
    matches([b.pluginId, b.owner, b.optionKey, resolveManagedKey(b), b.command]),
  );

  return (
    <div class="stack" style={{ gap: '14px' }}>
      <section class="card stack" aria-labelledby="ic-user-title" style={{ gap: '12px' }}>
        <h3 id="ic-user-title" style={{ margin: 0 }}>
          {t('inputconf.userSectionTitle', { count: filteredRows.length })}
        </h3>
        {filteredRows.length === 0 ? (
          <div class="small muted">{t('inputconf.userEmpty')}</div>
        ) : (
          <div class="stack" style={{ gap: '8px' }}>
            {filteredRows.map((row) => (
              <UserBindingRow
                key={row.draftId}
                row={row}
                conflict={props.conflictsByKey[`${row.section}|${row.normKey}`] || null}
                isPro={props.isPro}
                busy={props.busy}
                editing={editingId === row.draftId}
                recording={recordingTarget === row.draftId}
                onRecordingChange={(on) => setRecordingTarget(on ? row.draftId : null)}
                onToggleEdit={() => {
                  setEditingId((cur) => {
                    const next = cur === row.draftId ? null : row.draftId;
                    if (next === null && recordingTarget === row.draftId) setRecordingTarget(null);
                    return next;
                  });
                }}
                onUpdateRow={props.onUpdateRow}
                onDeleteRow={props.onDeleteRow}
                onUndoRow={props.onUndoRow}
              />
            ))}
          </div>
        )}
        <CustomBindingComposer
          pluginTargets={props.pluginTargets}
          isPro={props.isPro}
          busy={props.busy}
          recording={recordingTarget === '__composer__'}
          onRecordingChange={(on) => setRecordingTarget(on ? '__composer__' : null)}
          onAddBinding={props.onAddBinding}
        />
      </section>

      <PluginAndBridgeBindings
        managedBindings={filteredManaged}
        scriptOptBindings={filteredScriptOpt}
        hostBridgeBinding={props.hostBridgeBinding}
        conflictsByKey={props.conflictsByKey}
        busy={props.busy}
        onOpenStorePkg={props.onOpenStorePkg}
        onOpenSettings={props.onOpenSettings}
      />
    </div>
  );
}
