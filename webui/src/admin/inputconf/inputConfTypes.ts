import type { CASConflictPayload, FileRevision } from '../../shared/types';
import type { DryRunResult } from '../mpvconf/mpvConfHelpers';

export type InputConfDryRunResult = DryRunResult;
export type InputConfConflict = CASConflictPayload & { conflictFile?: string };

export interface RiskAssessment {
  level: 'safe' | 'high';
  verbs?: string[];
  reasons?: string[];
}
export interface InputConfLine {
  lineNo: number;
  kind: 'blank' | 'comment' | 'binding' | 'anchor_begin' | 'anchor_end';
  raw: string;
  insideAnchor?: boolean;
  section?: string;
  key?: string;
  normKey?: string;
  command?: string;
  comment?: string;
  isIgnore?: boolean;
  risk: RiskAssessment;
  keyWarnings?: string[];
}
export interface BindingEdit {
  op: 'upsert' | 'delete';
  lineNo?: number;
  section?: string;
  key?: string;
  command?: string;
  comment?: string;
}
export interface HighRiskChange {
  op: string;
  lineNo?: number;
  section?: string;
  key: string;
  command: string;
  risk: RiskAssessment;
}
export interface KeyWarningItem {
  lineNo?: number;
  key: string;
  warnings: string[];
}
export interface CatalogAction {
  id: string;
  category: string;
  defaultKey: string;
  command: string;
  labelEn: string;
  labelZh: string;
  descEn: string;
  descZh: string;
  altCommands?: Array<{ command: string; labelEn: string; labelZh: string }>;
}
export interface ConflictSource {
  source: string;
  owner: string;
  key: string;
  command: string;
  section?: string;
  priority: number;
  lineNo?: number;
  wins: boolean;
}
export interface ConflictItem {
  normKey: string;
  section?: string;
  winner: ConflictSource;
  sources: ConflictSource[];
}
export interface ManagedBindingItem {
  pluginId?: string;
  owner?: string;
  source?: string;
  optionKey?: string;
  scriptOptsName?: string;
  lineNo?: number;
  section?: string;
  key?: string;
  normKey?: string;
  defaultKey?: string;
  effectiveKey?: string;
  command: string;
  disabled?: boolean;
  overridden?: boolean;
  mode?: 'press' | 'hold' | string;
  comment?: string;
  l10n?: Record<string, { comment?: string }>;
}
export interface HostBridgeBinding {
  installed: boolean;
  key?: string;
  openKey?: string;
  defaultKey?: string;
  command?: string;
}
export interface PluginBindingTarget {
  id?: string;
  source?: string;
  pluginId?: string;
  owner?: string;
  command: string;
  defaultKey?: string;
  mode?: 'press' | 'hold' | string;
  label?: string;
  labelEn?: string;
  labelZh?: string;
  comment?: string;
  l10n?: Record<string, { comment?: string }>;
}
export interface InputConfSnapshotMeta {
  id: string;
  reason: string;
  createdAt: number;
  files?: Array<{ relPath: string }>;
}
export interface AttachedWindowInfo {
  windowId?: string;
  instanceId?: string;
  displayName?: string;
  mediaTitle?: string;
  mpvPid?: number;
  mpvConfigDir?: string;
}
export interface InputConfStateResp {
  env: { configDir: string; mpvBin: string; mpvFound: boolean; configSource: string };
  fileRevision: FileRevision;
  userBindings: InputConfLine[];
  managedBindings: ManagedBindingItem[];
  scriptOptBindings: ManagedBindingItem[];
  hostBridgeBinding?: HostBridgeBinding | null;
  conflicts: ConflictItem[];
  catalog: CatalogAction[];
  pluginTargets: PluginBindingTarget[];
  snapshots: InputConfSnapshotMeta[];
  attachedWindows?: AttachedWindowInfo[];
}
export interface LiveBindingEntry {
  key: string;
  cmd?: string;
  command?: string;
  section?: string;
  priority?: number;
  owner?: string;
  is_weak?: boolean;
  isWeak?: boolean;
  comment?: string;
}
export interface LiveBindingsResp {
  windowId: string;
  mpvConfigDir?: string;
  mpvInputConf: string;
  customInputConf: boolean;
  bindings: LiveBindingEntry[];
}
export interface StageInputConfResp {
  ok?: boolean;
  diff: string;
  dryRun?: DryRunResult | null;
  highRiskChanges?: HighRiskChange[];
  keyWarnings?: KeyWarningItem[];
  conflicts?: ConflictItem[];
  liveApplicableCount?: number;
  restartRequired?: boolean;
  restartReasons?: string[];
}
export interface CommitInputConfResp extends InputConfStateResp {
  snapshot?: InputConfSnapshotMeta;
  liveAppliedWindows?: number | string[];
  skippedCustomInputConfWindows?: number | string[];
  restartRequired?: boolean;
  restartReasons?: string[];
}
export interface HighRiskConfirmPayload {
  error: string;
  highRiskChanges: HighRiskChange[];
}
