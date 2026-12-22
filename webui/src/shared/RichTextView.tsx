import { h, VNode } from 'preact';
import { useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import type { RichText, RichTextNode } from './types';

function isSafeHttpUrl(url?: string): boolean {
  return !!url && /^https?:\/\//i.test(url.trim());
}

const SAFE_COLOR_NAMES = new Set([
  'black', 'white', 'red', 'green', 'blue', 'yellow', 'orange', 'purple', 'pink',
  'cyan', 'magenta', 'gray', 'grey', 'silver', 'gold', 'brown', 'navy', 'teal', 'lime', 'olive', 'maroon',
]);

function safeCssColor(raw?: string): string | undefined {
  if (!raw) return undefined;
  const s = raw.trim();
  if (/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(s)) return s;
  if (SAFE_COLOR_NAMES.has(s.toLowerCase())) return s.toLowerCase();
  return undefined;
}

function SpoilerSpan({ children, globalReveal }: { children: VNode[]; globalReveal: boolean }) {
  const { t } = useI18n();
  const [localReveal, setLocalReveal] = useState(false);
  const revealed = globalReveal || localReveal;
  return (
    <span
      class={revealed ? 'spoiler revealed' : 'spoiler'}
      title={revealed ? t('comp.spoilerHideTip') : t('comp.spoilerShowTip')}
      onClick={() => setLocalReveal((v) => !v)}
    >
      {children}
    </span>
  );
}

function renderNode(node: RichTextNode, idx: number, globalReveal: boolean, imgFallback: string): VNode | string | null {
  switch (node.kind) {
    case 'text':
      return node.text || '';
    case 'emoji':
      return <span key={idx} class="muted">{node.emoji || ''}</span>;
    case 'link': {
      const children = (node.children || []).map((c, i) => renderNode(c, i, globalReveal, imgFallback));
      if (node.hasUrl && isSafeHttpUrl(node.url)) {
        return (
          <a key={idx} class="rt-link" href={node.url} target="_blank" rel="noopener noreferrer">
            {children.length > 0 ? children : node.url}
          </a>
        );
      }
      return <span key={idx}>{children}</span>;
    }
    case 'image': {
      if (isSafeHttpUrl(node.url)) {
        return (
          <img
            key={idx}
            class="rt-img"
            src={node.url}
            alt="Embedded media"
            loading="lazy"
            referrerPolicy="no-referrer"
          />
        );
      }
      return <span key={idx} class="muted small">{imgFallback}</span>;
    }
    case 'styled': {
      const children = (node.children || []).map((c, i) => renderNode(c, i, globalReveal, imgFallback)) as VNode[];
      switch (node.style) {
        case 'BOLD':
          return <strong key={idx}>{children}</strong>;
        case 'ITALIC':
          return <em key={idx}>{children}</em>;
        case 'UNDERLINE':
          return <u key={idx}>{children}</u>;
        case 'STRIKE':
          return <s key={idx}>{children}</s>;
        case 'QUOTE':
          return <blockquote key={idx} class="rt-quote">{children}</blockquote>;
        case 'SPOILER':
          return <SpoilerSpan key={idx} globalReveal={globalReveal}>{children}</SpoilerSpan>;
        case 'COLOR': {
          const safeCol = safeCssColor(node.value);
          return <span key={idx} style={safeCol ? { color: safeCol } : undefined}>{children}</span>;
        }
        case 'SIZE': {
          const px = Number(node.value);
          const safePx = Number.isFinite(px) && px >= 10 && px <= 32 ? px : undefined;
          return <span key={idx} style={safePx ? { fontSize: `${safePx}px` } : undefined}>{children}</span>;
        }
        default:
          return <span key={idx}>{children}</span>;
      }
    }
    default:
      return null;
  }
}

export function RichTextView({ value, revealSpoilers }: { value?: RichText; revealSpoilers: boolean }) {
  const { t } = useI18n();
  if (!value || !value.nodes || value.nodes.length === 0) {
    return null;
  }
  const imgFallback = t('comp.imageFallback');
  return (
    <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>
      {value.nodes.map((n, i) => renderNode(n, i, revealSpoilers, imgFallback))}
    </div>
  );
}
