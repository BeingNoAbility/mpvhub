import { isZhLocale, type MessageKey, pickLocalizedField, type TemplateVars } from '../../i18n';
import { normalizeKeyToken } from '../../shared/mpvKeys';
import type {
  BindingEdit,
  CatalogAction,
  CommitInputConfResp,
  ConflictItem,
  InputConfStateResp,
  ManagedBindingItem,
  PluginBindingTarget,
} from './inputConfTypes';

export interface WorkingUserBinding {
  draftId: string;
  lineNo: number;
  section: string;
  key: string;
  normKey: string;
  command: string;
  comment: string;
  isIgnore: boolean;
  isHighRisk: boolean;
  riskReasons: string[];
  pendingKind: 'none' | 'new' | 'modified' | 'deleted';
}

export interface PresetResolution {
  activeKey: string;
  activeCmd: string;
  isDisabled: boolean;
  isCustomized: boolean;
  matchedDraftIds: string[];
  primaryLineNo: number;
  primaryDraftId: string | null;
  conflict: ConflictItem | null;
}

export const resolveManagedKey = (b: ManagedBindingItem): string =>
  (b.effectiveKey || b.key || b.defaultKey || '').trim();

export function resolveTargetLabel(target: PluginBindingTarget, locale: string): string {
  if (isZhLocale(locale) && target.labelZh) return target.labelZh;
  if (!isZhLocale(locale) && target.labelEn) return target.labelEn;
  const fb = target.label || target.comment || target.command;
  return pickLocalizedField(fb, target.l10n, 'comment', locale)
    .replace(/^!\s*/, '')
    .replace(/^menu:\s*/i, '')
    .trim();
}

export const countWindows = (v: number | string[] | undefined): number =>
  typeof v === 'number' ? v : Array.isArray(v) ? v.length : 0;

export function buildConflictMap(conflicts?: ConflictItem[]): Record<string, ConflictItem> {
  const out: Record<string, ConflictItem> = {};
  for (const item of conflicts || []) out[`${item.section || ''}|${item.normKey}`] = item;
  return out;
}

export function isDefaultOnlyOverride(c: ConflictItem): boolean {
  return (c.sources || []).filter((s) => s.source !== 'mpv-default').length <= 1;
}

export const formatMpvBindingLine = (key: string, section: string | undefined, command: string): string =>
  section?.trim() ? `${key} {${section.trim()}} ${command}` : `${key} ${command}`;

export function sourceLabelKey(source: string): MessageKey {
  switch (source) {
    case 'user-input-conf':
      return 'inputconf.srcUser';
    case 'plugin-managed':
      return 'inputconf.srcPluginManaged';
    case 'plugin-script-opt':
      return 'inputconf.srcPluginScriptOpt';
    case 'host-bridge':
      return 'inputconf.srcHostBridge';
    default:
      return 'inputconf.srcDefault';
  }
}

export function buildWorkingUserRows(
  baseLines: InputConfStateResp['userBindings'],
  editsByLine: Record<number, BindingEdit>,
  newEdits: Array<{ draftId: string; edit: BindingEdit }>,
): WorkingUserBinding[] {
  const existing: WorkingUserBinding[] = baseLines
    .filter((l) => l.kind === 'binding' && !l.insideAnchor)
    .map((line) => {
      const edit = editsByLine[line.lineNo];
      if (edit?.op === 'delete') {
        return {
          draftId: `line-${line.lineNo}`,
          lineNo: line.lineNo,
          section: line.section || '',
          key: line.key || '',
          normKey: line.normKey || normalizeKeyToken(line.key || ''),
          command: line.command || '',
          comment: line.comment || '',
          isIgnore: Boolean(line.isIgnore),
          isHighRisk: line.risk?.level === 'high',
          riskReasons: line.risk?.reasons || [],
          pendingKind: 'deleted',
        };
      }
      const key = edit?.key ?? line.key ?? '';
      const command = edit?.command ?? line.command ?? '';
      return {
        draftId: `line-${line.lineNo}`,
        lineNo: line.lineNo,
        section: edit?.section ?? line.section ?? '',
        key,
        normKey: normalizeKeyToken(key),
        command,
        comment: edit?.comment ?? line.comment ?? '',
        isIgnore: command.trim().toLowerCase() === 'ignore',
        isHighRisk: line.risk?.level === 'high',
        riskReasons: line.risk?.reasons || [],
        pendingKind: edit ? 'modified' : 'none',
      };
    });

  const appended: WorkingUserBinding[] = newEdits.map(({ draftId, edit }) => {
    const key = edit.key || '';
    const command = edit.command || '';
    return {
      draftId,
      lineNo: 0,
      section: edit.section || '',
      key,
      normKey: normalizeKeyToken(key),
      command,
      comment: edit.comment || '',
      isIgnore: command.trim().toLowerCase() === 'ignore',
      isHighRisk: false,
      riskReasons: [],
      pendingKind: 'new',
    };
  });

  return [...existing, ...appended];
}

export function resolvePresetState(
  action: CatalogAction,
  activeUserRows: WorkingUserBinding[],
  conflictsByKey: Record<string, ConflictItem>,
  catalog: readonly CatalogAction[] = [],
): PresetResolution {
  const defaultNorm = normalizeKeyToken(action.defaultKey);
  const isPointerAction = defaultNorm.startsWith('wheel_') || defaultNorm.startsWith('mbtn_');
  const otherDefaultKeys = new Set(
    catalog.filter((a) => a.id !== action.id).map((a) => normalizeKeyToken(a.defaultKey)),
  );
  const validCmds = new Set([
    action.command.trim(),
    ...(action.altCommands || []).map((v) => v.command.trim()),
  ]);
  const defaultRows = activeUserRows.filter((r) => r.section === '' && r.normKey === defaultNorm);
  const matchingDefaultRows = defaultRows.filter((r) => r.isIgnore || validCmds.has(r.command.trim()));
  const lastDefaultRow = defaultRows[defaultRows.length - 1] || null;
  const cmdRows = isPointerAction
    ? []
    : activeUserRows.filter(
        (r) =>
          r.section === '' &&
          !r.isIgnore &&
          validCmds.has(r.command.trim()) &&
          !otherDefaultKeys.has(r.normKey),
      );
  const lastCmdRow = cmdRows[cmdRows.length - 1] || null;

  const matchedIds = Array.from(
    new Set([...matchingDefaultRows.map((r) => r.draftId), ...cmdRows.map((r) => r.draftId)]),
  );

  if (lastDefaultRow?.isIgnore && (!lastCmdRow || lastCmdRow.normKey === defaultNorm)) {
    return {
      activeKey: action.defaultKey,
      activeCmd: action.command,
      isDisabled: true,
      isCustomized: true,
      matchedDraftIds: matchedIds,
      primaryLineNo: lastDefaultRow.lineNo,
      primaryDraftId: lastDefaultRow.draftId,
      conflict: conflictsByKey[`|${defaultNorm}`] || null,
    };
  }
  if (lastDefaultRow && validCmds.has(lastDefaultRow.command.trim())) {
    return {
      activeKey: lastDefaultRow.key,
      activeCmd: lastDefaultRow.command,
      isDisabled: false,
      isCustomized: lastDefaultRow.command.trim() !== action.command.trim(),
      matchedDraftIds: matchedIds,
      primaryLineNo: lastDefaultRow.lineNo,
      primaryDraftId: lastDefaultRow.draftId,
      conflict: conflictsByKey[`|${defaultNorm}`] || null,
    };
  }
  if (lastCmdRow) {
    return {
      activeKey: lastCmdRow.key,
      activeCmd: lastCmdRow.command,
      isDisabled: false,
      isCustomized: lastCmdRow.normKey !== defaultNorm || lastCmdRow.command.trim() !== action.command.trim(),
      matchedDraftIds: matchedIds,
      primaryLineNo: lastCmdRow.lineNo,
      primaryDraftId: lastCmdRow.draftId,
      conflict: conflictsByKey[`|${lastCmdRow.normKey}`] || null,
    };
  }
  return {
    activeKey: action.defaultKey,
    activeCmd: action.command,
    isDisabled: false,
    isCustomized: false,
    matchedDraftIds: matchedIds,
    primaryLineNo: 0,
    primaryDraftId: null,
    conflict: conflictsByKey[`|${defaultNorm}`] || null,
  };
}

export function formatCommitBanner(
  res: CommitInputConfResp,
  t: (key: MessageKey, vars?: TemplateVars) => string,
): string {
  const liveCount = countWindows(res.liveAppliedWindows);
  const skippedCount = countWindows(res.skippedCustomInputConfWindows);
  const skipSuffix = skippedCount > 0 ? t('inputconf.commitSkippedCustom', { count: skippedCount }) : '';
  if (liveCount > 0 && !res.restartRequired) {
    return `${t('inputconf.commitLiveOk', { count: liveCount })}${skipSuffix}`;
  }
  if (liveCount > 0 && res.restartRequired) {
    return `${t('inputconf.commitPartialOk', { count: liveCount })}${skipSuffix}`;
  }
  return `${t('inputconf.commitRestartOk')}${skipSuffix}`;
}
