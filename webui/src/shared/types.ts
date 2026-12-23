export interface ExtensionCapabilities {
  adminSchema?: boolean;
  adminTune?: boolean;
  adminSave?: boolean;
  adminAction?: boolean;
  companionManifest?: boolean;
  companionState?: boolean;
  companionTune?: boolean;
  companionAction?: boolean;
}

export interface ExtensionDecl {
  protocolVersion: string;
  pluginId: string;
  displayName: string;
  configFile?: string;
  configMode?: '0600' | '0644';
  capabilities: ExtensionCapabilities;
  allowedCompanionRoutes?: string[];
}

export interface CompanionExtensionDecl {
  protocolVersion: string;
  pluginId: string;
  displayName: string;
  companionManifest?: boolean;
  companionState?: boolean;
  companionTune?: boolean;
  companionAction?: boolean;
  allowedCompanionRoutes?: string[];
}

export interface PublicInstance {
  instanceId: string;
  role: string;
  mpvPid: number;
  mediaTitle: string;
  displayName: string;
  extensions?: ExtensionDecl[];
  startedAt: number;
}

export interface CompanionPublicInstance {
  instanceId: string;
  mpvPid: number;
  mediaTitle: string;
  displayName: string;
  extensions?: CompanionExtensionDecl[];
  startedAt: number;
}

export interface FileRevision {
  path: string;
  exists: boolean;
  mtimeUnixNano: number;
  sha256: string;
}

export interface CASConflictPayload {
  expectedRevision: FileRevision;
  actualRevision: FileRevision;
  currentDiskText: string;
  diskDiffFromExpected?: string;
  secretsRedacted?: boolean;
}

export interface SecretFieldState {
  configured: boolean;
  source?: 'file' | 'env';
  maskedHint?: string;
}

export interface OptionChoiceL10n {
  label?: string;
}

export interface OptionChoice {
  value: string | number;
  label: string;
  l10n?: Record<string, OptionChoiceL10n>;
}

export function normalizeOptionChoice(opt: string | OptionChoice): OptionChoice {
  if (typeof opt === 'string') {
    return { value: opt, label: opt };
  }
  return { value: opt.value, label: opt.label || String(opt.value), l10n: opt.l10n };
}

export interface RichTextNode {
  kind: 'text' | 'styled' | 'link' | 'image' | 'emoji';
  text?: string;
  style?: string;
  value?: string;
  url?: string;
  hasUrl?: boolean;
  emoji?: string;
  children?: RichTextNode[];
}

export interface RichText {
  nodes: RichTextNode[];
  hasSpoiler: boolean;
}

export function formatTime(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '00:00';
  const s = Math.floor(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  const mm = String(m).padStart(2, '0');
  const rr = String(r).padStart(2, '0');
  return h > 0 ? `${h}:${mm}:${rr}` : `${mm}:${rr}`;
}

export function formatUnixTs(ts: number): string {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}
