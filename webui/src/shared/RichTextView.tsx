import type { VNode } from 'preact';
import { useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import type { RichText, RichTextNode } from './types';

function isSafeHttpUrl(url?: string): boolean {
  return !!url && /^https?:\/\//i.test(url.trim());
}

function isSafeHttpsUrl(url?: string): boolean {
  return !!url && /^https:\/\//i.test(url.trim());
}

const SAFE_COLOR_NAMES = new Set([
  'black',
  'white',
  'red',
  'green',
  'blue',
  'yellow',
  'orange',
  'purple',
  'pink',
  'cyan',
  'magenta',
  'gray',
  'grey',
  'silver',
  'gold',
  'brown',
  'navy',
  'teal',
  'lime',
  'olive',
  'maroon',
]);

function safeCssColor(raw?: string): string | undefined {
  if (!raw) return undefined;
  const s = raw.trim();
  if (/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(s)) return s;
  if (SAFE_COLOR_NAMES.has(s.toLowerCase())) return s.toLowerCase();
  return undefined;
}

function MaskedSpan({ children, globalReveal }: { children: VNode[]; globalReveal: boolean }) {
  const { t } = useI18n();
  const [localOverride, setLocalOverride] = useState<{ base: boolean; revealed: boolean } | null>(null);
  const revealed =
    localOverride && localOverride.base === globalReveal ? localOverride.revealed : globalReveal;
  const toggle = () => setLocalOverride({ base: globalReveal, revealed: !revealed });
  return (
    <button
      type="button"
      aria-pressed={revealed ? 'true' : 'false'}
      aria-label={revealed ? undefined : t('comp.maskedShowTip')}
      class={revealed ? 'spoiler revealed' : 'spoiler'}
      title={revealed ? t('comp.maskedHideTip') : t('comp.maskedShowTip')}
      onClick={(e) => {
        e.stopPropagation();
        toggle();
      }}
    >
      <span aria-hidden={revealed ? undefined : 'true'}>{children}</span>
    </button>
  );
}

function renderStyledNode(node: RichTextNode, idx: number, children: VNode[], globalReveal: boolean): VNode {
  switch (node.style) {
    case 'bold':
      return <strong key={idx}>{children}</strong>;
    case 'italic':
      return <em key={idx}>{children}</em>;
    case 'underline':
      return <u key={idx}>{children}</u>;
    case 'strike':
      return <s key={idx}>{children}</s>;
    case 'code':
      return (
        <code
          key={idx}
          style={{
            background: 'var(--panel-inset)',
            padding: '1px 4px',
            borderRadius: '4px',
            fontSize: '0.92em',
          }}
        >
          {children}
        </code>
      );
    case 'quote':
      return (
        <blockquote key={idx} class="rt-quote">
          {children}
        </blockquote>
      );
    case 'masked':
      return (
        <MaskedSpan key={idx} globalReveal={globalReveal}>
          {children}
        </MaskedSpan>
      );
    case 'muted':
      return (
        <span key={idx} class="muted">
          {children}
        </span>
      );
    case 'color': {
      const safeCol = safeCssColor(node.value);
      return (
        <span key={idx} style={safeCol ? { color: safeCol } : undefined}>
          {children}
        </span>
      );
    }
    case 'size': {
      const px = Number(node.value);
      const safePx = Number.isFinite(px) && px >= 10 && px <= 32 ? px : undefined;
      return (
        <span key={idx} style={safePx ? { fontSize: `${safePx}px` } : undefined}>
          {children}
        </span>
      );
    }
    default:
      return <span key={idx}>{children}</span>;
  }
}

function renderNode(
  node: RichTextNode,
  idx: number,
  globalReveal: boolean,
  imgFallback: string,
): VNode | string | null {
  switch (node.kind) {
    case 'text':
      return node.text || '';
    case 'link': {
      const children = (node.children || []).map((c, i) => renderNode(c, i, globalReveal, imgFallback));
      const label = children.length > 0 ? children : node.text || node.url || '';
      if (isSafeHttpUrl(node.url)) {
        return (
          <a key={idx} class="rt-link" href={node.url} target="_blank" rel="noopener noreferrer">
            {label}
          </a>
        );
      }
      return <span key={idx}>{children.length > 0 ? children : node.text || ''}</span>;
    }
    case 'image': {
      if (isSafeHttpsUrl(node.url)) {
        return (
          <img
            key={idx}
            class="rt-img"
            src={node.url}
            alt={node.alt || imgFallback}
            loading="lazy"
            referrerPolicy="no-referrer"
          />
        );
      }
      return (
        <span key={idx} class="muted small">
          {node.alt || imgFallback}
        </span>
      );
    }
    case 'styled': {
      const children = (node.children || []).map((c, i) =>
        renderNode(c, i, globalReveal, imgFallback),
      ) as VNode[];
      return renderStyledNode(node, idx, children, globalReveal);
    }
    default:
      return null;
  }
}

export function hasMaskedRichText(value?: RichText): boolean {
  if (!value?.nodes) return false;
  const walk = (nodes: RichTextNode[]): boolean =>
    nodes.some(
      (n) => (n.kind === 'styled' && n.style === 'masked') || (n.children ? walk(n.children) : false),
    );
  return walk(value.nodes);
}

export function RichTextView({ value, revealMasked }: { value?: RichText; revealMasked: boolean }) {
  const { t } = useI18n();
  if (!value?.nodes || value.nodes.length === 0) {
    return null;
  }
  const imgFallback = t('comp.imageFallback');
  return (
    <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>
      {value.nodes.map((n, i) => renderNode(n, i, revealMasked, imgFallback))}
    </div>
  );
}
