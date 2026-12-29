import type { JSX } from 'preact';
import { useMemo } from 'preact/hooks';

interface IconProps {
  size?: number;
}

let brandMarkSeq = 0;

function Svg({ size = 15, children }: IconProps & { children: JSX.Element | JSX.Element[] }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
      style={{ flexShrink: 0 }}
    >
      {children}
    </svg>
  );
}

export const BrandMark = ({ size = 26 }: IconProps) => {
  const uid = useMemo(() => `bm-${++brandMarkSeq}`, []);
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 64 64"
      fill="none"
      aria-hidden="true"
      style={{ flexShrink: 0 }}
    >
      <defs>
        <linearGradient id={`${uid}-body`} x1="8" y1="12" x2="52" y2="56" gradientUnits="userSpaceOnUse">
          <stop offset="0%" style={{ stopColor: 'var(--brand-a)' }} />
          <stop offset="100%" style={{ stopColor: 'var(--brand-b)' }} />
        </linearGradient>
        <linearGradient id={`${uid}-mod`} x1="43" y1="6" x2="58" y2="21" gradientUnits="userSpaceOnUse">
          <stop offset="0%" style={{ stopColor: 'var(--brand-mod-a)' }} />
          <stop offset="100%" style={{ stopColor: 'var(--brand-mod-b)' }} />
        </linearGradient>
      </defs>
      <path
        d="M18 12 H35 Q39 12 39 16 V21 Q39 25 43 25 H48 Q52 25 52 29 V46 Q52 56 42 56 H18 Q8 56 8 46 V22 Q8 12 18 12 Z"
        fill={`url(#${uid}-body)`}
      />
      <rect x="43" y="6" width="15" height="15" rx="4.5" fill={`url(#${uid}-mod)`} />
      <path
        d="M23.5 27.6 C23.5 25.8 25.45 24.72 26.98 25.66 L39.2 33.06 C40.66 33.94 40.66 36.06 39.2 36.94 L26.98 44.34 C25.45 45.28 23.5 44.2 23.5 42.4 Z"
        fill="var(--accent-text)"
      />
    </svg>
  );
};

export const IconHome = (p: IconProps) => (
  <Svg {...p}>
    <path d="M3 10.5 12 3l9 7.5" />
    <path d="M5 9.5V20h14V9.5" />
  </Svg>
);

export const IconDoctor = (p: IconProps) => (
  <Svg {...p}>
    <path
      d="M12 21s-7-4.4-7-10.2C5 7.4 7.7 5 10.7 5c1.5 0 2.8.8 3.3 2 .5-1.2 1.8-2 3.3-2C20.3 5 23 7.4 23 10.8 23 16.6 16 21 12 21Z"
      transform="scale(0.86) translate(1.8 1.4)"
    />
    <path d="M9.5 12.2h5M12 9.7v5" />
  </Svg>
);

export const IconSliders = (p: IconProps) => (
  <Svg {...p}>
    <line x1="4" y1="6" x2="20" y2="6" />
    <line x1="4" y1="12" x2="20" y2="12" />
    <line x1="4" y1="18" x2="20" y2="18" />
    <circle cx="9" cy="6" r="2" fill="currentColor" />
    <circle cx="15" cy="12" r="2" fill="currentColor" />
    <circle cx="11" cy="18" r="2" fill="currentColor" />
  </Svg>
);

export const IconKeyboard = (p: IconProps) => (
  <Svg {...p}>
    <rect x="2.5" y="5.5" width="19" height="13" rx="2.5" />
    <path d="M6.5 9.5h.01M10 9.5h.01M13.5 9.5h.01M17.5 9.5h.01" />
    <path d="M6.5 12.5h.01M10 12.5h.01M13.5 12.5h.01M17.5 12.5h.01" />
    <line x1="7.5" y1="15.5" x2="16.5" y2="15.5" />
  </Svg>
);

export const IconPhone = (p: IconProps) => (
  <Svg {...p}>
    <rect x="6" y="2" width="12" height="20" rx="2.5" />
    <line x1="11" y1="18" x2="13" y2="18" />
  </Svg>
);

export const IconStore = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 2 3 7l9 5 9-5-9-5Z" />
    <path d="M3 17l9 5 9-5" />
    <path d="M3 12l9 5 9-5" />
  </Svg>
);

export const IconPuzzle = (p: IconProps) => (
  <Svg {...p}>
    <rect x="4" y="4" width="7" height="7" rx="1.5" />
    <rect x="13" y="4" width="7" height="7" rx="1.5" />
    <rect x="4" y="13" width="7" height="7" rx="1.5" />
    <rect x="13" y="13" width="7" height="7" rx="1.5" />
  </Svg>
);

export const IconBolt = (p: IconProps) => (
  <Svg {...p}>
    <polygon points="13 2 4 14 12 14 11 22 20 10 12 10 13 2" />
  </Svg>
);

export const IconRefresh = (p: IconProps) => (
  <Svg {...p}>
    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
    <polyline points="21 3 21 9 15 9" />
  </Svg>
);

export const IconSparkles = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8Z" />
    <path d="M19 16l.9 2.1L22 19l-2.1.9L19 22l-.9-2.1L16 19l2.1-.9Z" />
  </Svg>
);

export const IconCheck = (p: IconProps) => (
  <Svg {...p}>
    <polyline points="20 6 9 17 4 12" />
  </Svg>
);

export const IconShield = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 3 4.5 6v6c0 4.6 3.2 8.4 7.5 9.5 4.3-1.1 7.5-4.9 7.5-9.5V6L12 3Z" />
    <polyline points="9 12.2 11 14.2 15.2 10" />
  </Svg>
);

export const IconSettings = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="3" />
    <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.01a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" />
  </Svg>
);

export const IconPower = (p: IconProps) => (
  <Svg {...p}>
    <path d="M18.36 6.64a9 9 0 1 1-12.73 0" />
    <line x1="12" y1="2" x2="12" y2="12" />
  </Svg>
);

export const IconSun = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41" />
  </Svg>
);

export const IconMoon = (p: IconProps) => (
  <Svg {...p}>
    <path d="M20.5 14.5A8.5 8.5 0 1 1 9.5 3.5a6.8 6.8 0 0 0 11 11Z" />
  </Svg>
);

export const IconAutoTheme = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="9" />
    <path d="M12 3v18a9 9 0 0 0 0-18Z" fill="currentColor" opacity="0.28" />
  </Svg>
);

export const IconLayout = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4" width="18" height="16" rx="3" />
    <line x1="3" y1="15" x2="21" y2="15" />
    <circle cx="8" cy="17.5" r="0.8" fill="currentColor" />
  </Svg>
);

export const IconWand = (p: IconProps) => (
  <Svg {...p}>
    <path d="m15 4-1 2.5L11.5 7.5 14 8.5 15 11l1-2.5 2.5-1L16 6.5 15 4Z" />
    <path d="M4 20 12.5 11.5" />
    <path d="M7 5v2M6 6h2" />
  </Svg>
);

export const IconPrism = (p: IconProps) => (
  <Svg {...p}>
    <polygon points="12 3 21 19 3 19 12 3" />
    <line x1="12" y1="3" x2="12" y2="19" opacity="0.45" />
  </Svg>
);

export const IconFont = (p: IconProps) => (
  <Svg {...p}>
    <polyline points="4 7 4 4 20 4 20 7" />
    <line x1="9" y1="20" x2="15" y2="20" />
    <line x1="12" y1="4" x2="12" y2="20" />
  </Svg>
);

export function CategoryIcon({ category, size = 16 }: { category: string; size?: number }) {
  switch (category) {
    case 'ui':
      return (
        <span class="cat-icon cat-ui">
          <IconLayout size={size} />
        </span>
      );
    case 'extension':
      return (
        <span class="cat-icon cat-extension">
          <IconPuzzle size={size} />
        </span>
      );
    case 'script':
      return (
        <span class="cat-icon cat-script">
          <IconWand size={size} />
        </span>
      );
    case 'shader':
      return (
        <span class="cat-icon cat-shader">
          <IconPrism size={size} />
        </span>
      );
    default:
      return (
        <span class="cat-icon cat-font">
          <IconFont size={size} />
        </span>
      );
  }
}

export const IllustCinemaHome = () => (
  <svg width="112" height="84" viewBox="0 0 112 84" fill="none" aria-hidden="true" style={{ flexShrink: 0 }}>
    <rect
      x="8"
      y="10"
      width="96"
      height="58"
      rx="12"
      fill="var(--accent-bg)"
      stroke="var(--accent-border)"
      stroke-width="1.5"
    />
    <rect
      x="16"
      y="18"
      width="80"
      height="42"
      rx="7"
      fill="var(--panel)"
      stroke="var(--border-strong)"
      stroke-width="1.2"
    />
    <circle cx="56" cy="39" r="12" fill="var(--accent)" opacity="0.16" />
    <path
      d="M52.5 33.8c0-.7.76-1.12 1.35-.75l7.2 4.6c.55.35.55 1.15 0 1.5l-7.2 4.6c-.59.37-1.35-.05-1.35-.75v-9.2Z"
      fill="var(--accent)"
    />
    <rect x="28" y="72" width="56" height="4" rx="2" fill="var(--border-strong)" />
    <circle cx="92" cy="14" r="3" fill="var(--accent)" opacity="0.65" />
    <circle cx="20" cy="70" r="2.2" fill="var(--warn)" opacity="0.7" />
  </svg>
);

export const IllustPhoneRemote = () => (
  <svg
    width="150"
    height="220"
    viewBox="0 0 150 220"
    fill="none"
    aria-hidden="true"
    style={{ flexShrink: 0 }}
  >
    <rect
      x="18"
      y="8"
      width="114"
      height="204"
      rx="22"
      fill="var(--panel)"
      stroke="var(--border-strong)"
      stroke-width="2"
    />
    <rect x="58" y="17" width="34" height="5" rx="2.5" fill="var(--border-strong)" />
    <rect
      x="30"
      y="34"
      width="90"
      height="50"
      rx="10"
      fill="var(--accent-bg)"
      stroke="var(--accent-border)"
      stroke-width="1.2"
    />
    <path
      d="M70 51.5c0-.65.72-1.05 1.28-.7l6.9 4.35c.52.33.52 1.08 0 1.4l-6.9 4.35c-.56.35-1.28-.05-1.28-.7v-8.7Z"
      fill="var(--accent)"
    />
    <rect
      x="30"
      y="96"
      width="90"
      height="22"
      rx="7"
      fill="var(--panel-inset)"
      stroke="var(--border)"
      stroke-width="1"
    />
    <rect x="38" y="104" width="44" height="6" rx="3" fill="var(--border-strong)" />
    <circle cx="108" cy="107" r="4" fill="var(--ok)" opacity="0.8" />
    <rect
      x="30"
      y="126"
      width="90"
      height="22"
      rx="7"
      fill="var(--panel-inset)"
      stroke="var(--border)"
      stroke-width="1"
    />
    <rect x="38" y="134" width="56" height="6" rx="3" fill="var(--border-strong)" />
    <rect x="30" y="162" width="90" height="4" rx="2" fill="var(--border)" />
    <rect x="30" y="162" width="52" height="4" rx="2" fill="var(--accent)" />
    <circle cx="82" cy="164" r="4.5" fill="var(--accent)" />
    <circle cx="52" cy="186" r="10" fill="var(--panel-inset)" stroke="var(--border)" />
    <circle cx="75" cy="186" r="12" fill="var(--accent)" />
    <path d="M72.6 182.2l5.8 3.8-5.8 3.8v-7.6Z" fill="var(--accent-text)" />
    <circle cx="98" cy="186" r="10" fill="var(--panel-inset)" stroke="var(--border)" />
  </svg>
);
