import type { ComponentChildren, JSX } from 'preact';
import { useEffect, useRef } from 'preact/hooks';

export function ToggleSwitch({
  checked,
  disabled = false,
  onChange,
  labelOn,
  labelOff,
  ariaLabel,
}: {
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
  labelOn?: string;
  labelOff?: string;
  ariaLabel?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked ? 'true' : 'false'}
      aria-label={ariaLabel}
      disabled={disabled}
      class={`toggle-wrap ${checked ? 'is-on' : ''}`}
      onClick={() => {
        if (!disabled) onChange(!checked);
      }}
    >
      <span class="toggle-track" aria-hidden="true">
        <span class="toggle-knob" />
      </span>
      {(labelOn || labelOff) && <span class="toggle-label">{checked ? labelOn : labelOff}</span>}
    </button>
  );
}

const FOCUSABLE_SEL =
  'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

function handleDialogTabKey(e: KeyboardEvent, dialog: HTMLDivElement): void {
  if (typeof dialog.querySelectorAll !== 'function') return;
  const focusables = Array.from(dialog.querySelectorAll<HTMLElement>(FOCUSABLE_SEL));
  if (focusables.length === 0) {
    e.preventDefault();
    if (typeof dialog.focus === 'function') dialog.focus();
    return;
  }
  const first = focusables[0];
  const last = focusables[focusables.length - 1];
  if (!first || !last) return;
  const active = document.activeElement;
  const inside = typeof dialog.contains === 'function' ? dialog.contains(active) : true;
  if (e.shiftKey) {
    if (active === first || !inside) {
      e.preventDefault();
      last.focus();
    }
  } else if (active === last || !inside) {
    e.preventDefault();
    first.focus();
  }
}

export function ModalDialog({
  labelledBy,
  ariaLabel,
  onClose,
  canClose = true,
  style,
  children,
}: {
  labelledBy?: string;
  ariaLabel?: string;
  onClose: () => void;
  canClose?: boolean;
  style?: JSX.CSSProperties;
  children: ComponentChildren;
}) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const canCloseRef = useRef(canClose);
  canCloseRef.current = canClose;

  useEffect(() => {
    const prevFocused =
      typeof document !== 'undefined' ? (document.activeElement as HTMLElement | null) : null;
    const el = dialogRef.current;
    if (el) {
      const firstFocusable =
        typeof el.querySelector === 'function' ? el.querySelector<HTMLElement>(FOCUSABLE_SEL) : null;
      const target = firstFocusable || el;
      if (typeof target.focus === 'function') target.focus();
    }

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (canCloseRef.current) {
          e.preventDefault();
          e.stopPropagation();
          onCloseRef.current();
        }
        return;
      }
      if (e.key === 'Tab' && dialogRef.current) {
        handleDialogTabKey(e, dialogRef.current);
      }
    };

    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      if (prevFocused && typeof prevFocused.focus === 'function') {
        prevFocused.focus();
      }
    };
  }, []);

  return (
    <div class="modal-backdrop">
      <button
        type="button"
        class="modal-backdrop-scrim"
        tabIndex={-1}
        aria-hidden="true"
        onClick={() => {
          if (canClose) onClose();
        }}
      />
      <div
        ref={dialogRef}
        class="card modal-card stack"
        role="dialog"
        aria-modal="true"
        aria-labelledby={labelledBy}
        aria-label={labelledBy ? undefined : ariaLabel}
        tabIndex={-1}
        style={style}
      >
        {children}
      </div>
    </div>
  );
}
