import { translate } from '../i18n';
import type { EmptyState, OptionChoice, RichText } from '../shared/types';

export type CompanionAuthState = 'loading' | 'ready' | 'pair';

// Window playback state owned directly by Studio via mpvSocket (never mixed with plugin state).
export interface MpvWindowState {
  windowId: string;
  displayName: string;
  mediaTitle: string;
  paused: boolean;
  timePos: number;
  duration: number;
  volume: number;
  speed: number;
}

// Extension-private live state served by GET /ext/v1/companion/state ({ revision, state }).
export type ExtState = Record<string, unknown>;

export interface CompanionStateEnvelope {
  revision: number;
  state: ExtState;
}

export interface BrowseTargetSpec {
  id: string;
  label: string;
  searchable?: boolean;
  initialLoad?: boolean;
  placeholder?: string;
  switchToTabId?: string;
}

export interface ControlMetricSpec {
  key: string;
  label: string;
  unit?: string;
}

export interface ControlToggleSpec {
  key: string;
  label?: string;
  onLabel: string;
  offLabel: string;
}

export interface ControlSliderSpec {
  key: string;
  label: string;
  min: number;
  max: number;
  step: number;
  format?: 'percent' | 'number';
  unit?: string;
}

export interface ControlSelectSpec {
  key: string;
  label: string;
  options: (string | OptionChoice)[];
}

export interface ControlStepperSpec {
  key: string;
  label: string;
  actionId: string;
  step: number;
  unit?: string;
}

export interface ControlActionSpec {
  actionId: string;
  label: string;
  value?: number;
  variant?: 'default' | 'primary' | 'danger';
}

export interface QuickActionSpec {
  actionId: string;
  key?: string;
  value?: number;
  onLabel: string;
  offLabel?: string;
}

export interface SortOptionSpec {
  value: string;
  label: string;
}

export interface EntryAction {
  actionId: string;
  label: string;
  variant?: 'default' | 'primary' | 'danger';
  confirmText?: string;
}

export interface ManifestTab {
  id: string;
  label: string;
  primitive: string; // 'controls' | 'browser' | 'feed' (unknown future primitive downgrades gracefully)
  title?: string;
  // feed fields
  endpoint?: string;
  detailEndpoint?: string;
  sortOptions?: SortOptionSpec[];
  maskedToggle?: boolean;
  // browser fields
  browseEndpoint?: string;
  selectEndpoint?: string;
  targets?: BrowseTargetSpec[];
  searchable?: boolean;
  initialLoad?: boolean;
  placeholder?: string;
  switchToTabId?: string;
  // controls fields
  metrics?: ControlMetricSpec[];
  toggles?: ControlToggleSpec[];
  sliders?: ControlSliderSpec[];
  selects?: ControlSelectSpec[];
  steppers?: ControlStepperSpec[];
  actions?: ControlActionSpec[];
}

export interface CompanionManifest {
  protocolVersion?: string;
  schemaVersion?: number;
  pluginId: string;
  displayName: string;
  statusMetric?: { key: string; label: string; unit?: string };
  quickActions?: QuickActionSpec[];
  tabs: ManifestTab[];
}

export interface FeedChildEntry {
  id: string;
  subtitle?: string;
  timestamp?: number;
  badge?: string;
  body: RichText;
}

export interface FeedEntry {
  id: string;
  title?: string;
  subtitle?: string;
  timestamp?: number;
  badge?: string;
  metrics?: string[];
  summary?: string;
  body?: RichText;
  hasDetail?: boolean;
  children?: FeedChildEntry[];
  actions?: EntryAction[];
}

export interface FeedResp {
  status: 'loading' | 'ready' | 'empty' | 'error';
  header?: string;
  sortMode?: string;
  total?: number;
  nextCursor?: string;
  emptyState?: EmptyState;
  error?: string;
  items: FeedEntry[];
}

export interface FeedDetailResp {
  status: 'ready' | 'error';
  entry?: FeedEntry;
  error?: string;
}

export interface BrowseNode {
  id: string;
  title: string;
  subtitle?: string;
  badge?: string;
  expandable?: boolean;
  active?: boolean;
  actions?: EntryAction[];
}

export interface BrowseResp {
  status?: 'loading' | 'ready' | 'empty' | 'error';
  header?: string;
  nextCursor?: string;
  emptyState?: EmptyState;
  error?: string;
  items: BrowseNode[];
}

export interface Breadcrumb {
  id: string;
  title: string;
}

export interface BrowseSpec {
  target: BrowseTargetSpec | null;
  searchable: boolean;
  initialLoad: boolean;
  placeholder: string;
  switchToTabId?: string;
}

export const MAX_LOADING_POLLS = 8;
export const KNOWN_PRIMITIVES = new Set(['controls', 'browser', 'feed']);

export function formatPairError(error?: string, attemptsRemaining?: number, status?: number): string {
  if (error === 'pairing_invalidated' || error === 'locked_out') {
    return translate('comp.pairInvalidated');
  }
  if (error === 'pairing_expired' || error === 'expired') {
    return translate('comp.pairExpired');
  }
  if (error === 'missing_credentials') {
    return translate('comp.pairNeedSixDigits');
  }
  if (error === 'invalid_pairing_code' || error === 'invalid_code') {
    if (typeof attemptsRemaining === 'number') {
      return translate('comp.pairWrong', { remain: attemptsRemaining });
    }
    return translate('comp.pairFail', { msg: error });
  }
  if (error === 'network_unreachable') {
    return translate('comp.pairNetErr', { msg: error });
  }
  return translate('comp.pairFail', { msg: error || String(status || 'error') });
}

export function mergeUniqueById<T extends { id: string }>(prev: T[], next: T[]): T[] {
  const seen = new Set(prev.map((it) => it.id));
  const merged = [...prev];
  for (const it of next) {
    if (!seen.has(it.id)) {
      seen.add(it.id);
      merged.push(it);
    }
  }
  return merged;
}

export function resolveBrowseSpec(
  tab: ManifestTab | null,
  browseTarget: string,
  defaultPlaceholder: string,
): BrowseSpec {
  const target = tab?.targets?.find((tg) => tg.id === browseTarget) || tab?.targets?.[0] || null;
  return {
    target,
    searchable: target ? (target.searchable ?? true) : (tab?.searchable ?? true),
    initialLoad: target ? Boolean(target.initialLoad) : Boolean(tab?.initialLoad),
    placeholder: target?.placeholder || tab?.placeholder || defaultPlaceholder,
    switchToTabId: target?.switchToTabId || tab?.switchToTabId,
  };
}

export function sanitizeControlId(prefix: string, key: string): string {
  return `${prefix}-${key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
}
