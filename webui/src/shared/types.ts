export interface ExtensionDecl {
  pluginId: string;
  displayName: string;
  configFile?: string;
  adminSchemaEndpoint?: string;
  adminValidateEndpoint?: string;
  adminReloadEndpoint?: string;
  companionManifestEndpoint?: string;
  allowedCompanionRoutes?: string[];
}

export interface PublicInstance {
  instanceId: string;
  kind: string;
  pid: number;
  mpvPid: number;
  mediaTitle: string;
  displayName: string;
  extensions?: ExtensionDecl[];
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
