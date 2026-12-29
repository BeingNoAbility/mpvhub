import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { type MessageKey, useI18n } from '../../i18n';
import {
  eventToMpvKey,
  formatMpvKeyDisplay,
  getMpvKeyWarning,
  MPV_QUICK_PICK_KEYS,
  type MpvKeyWarningCode,
  type MpvQuickPickKey,
  shouldShowKeyDisplayHint,
} from '../../shared/mpvKeys';

function detectRecordedShiftWarning(ev: KeyboardEvent, mapped: string): MpvKeyWarningCode | null {
  if (!ev.shiftKey) return null;
  if (ev.code === 'Space' || ev.key === ' ' || /(?:^|\+)SPACE$/.test(mapped)) return 'shift_space';
  if (/(?:^|\+)[0-9]$/.test(mapped)) return 'shift_digit';
  return null;
}

const QUICK_PICK_LABELS: Record<MpvQuickPickKey, MessageKey> = {
  ESC: 'inputconf.quickEsc',
  MBTN_LEFT_DBL: 'inputconf.quickMbtnLeftDbl',
  MBTN_RIGHT: 'store.kbMbtnRight',
  WHEEL_UP: 'inputconf.quickWheelUp',
  WHEEL_DOWN: 'inputconf.quickWheelDown',
  PLAY: 'inputconf.quickPlay',
  NEXT: 'inputconf.quickNext',
  PREV: 'inputconf.quickPrev',
};

export interface KeyRecorderControlProps {
  value: string;
  label: string;
  disabled?: boolean;
  busy?: boolean;
  allowManualInput?: boolean;
  recording?: boolean;
  onRecordingChange?: (next: boolean) => void;
  onChange: (nextKey: string) => void;
  inputId?: string;
  placeholder?: string;
}

export function KeyRecorderControl({
  value,
  label,
  disabled = false,
  busy = false,
  allowManualInput = false,
  recording,
  onRecordingChange,
  onChange,
  inputId,
  placeholder,
}: KeyRecorderControlProps) {
  const { t } = useI18n();
  const [internalRec, setInternalRec] = useState(false);
  const [statusMsg, setStatusMsg] = useState('');
  const [recWarning, setRecWarning] = useState<MpvKeyWarningCode | null>(null);
  const triggerBtnRef = useRef<HTMLButtonElement | null>(null);
  const prevValueRef = useRef(value);
  const capturedValueRef = useRef<string | null>(null);
  const isControlled = recording !== undefined;
  const isRecording = isControlled ? recording : internalRec;

  useEffect(() => {
    const prev = prevValueRef.current;
    prevValueRef.current = value;
    if (value !== prev) {
      if (capturedValueRef.current !== null && value === capturedValueRef.current) {
        capturedValueRef.current = null;
      } else {
        capturedValueRef.current = null;
        setRecWarning(null);
      }
    }
  }, [value]);

  const setRec = useCallback(
    (next: boolean) => {
      if (!isControlled) setInternalRec(next);
      onRecordingChange?.(next);
    },
    [isControlled, onRecordingChange],
  );

  const restoreFocus = useCallback(() => {
    const btn = triggerBtnRef.current;
    if (btn && typeof btn.focus === 'function') btn.focus();
  }, []);

  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const tRef = useRef(t);
  tRef.current = t;

  useEffect(() => {
    if (!isRecording) return;

    const onKeyDown = (ev: KeyboardEvent) => {
      ev.preventDefault();
      ev.stopPropagation();
      const mapped = eventToMpvKey(ev);
      if (mapped === '__CANCEL__') {
        setRec(false);
        setStatusMsg(tRef.current('inputconf.recCancelled'));
        restoreFocus();
      } else if (mapped) {
        capturedValueRef.current = mapped;
        setRecWarning(detectRecordedShiftWarning(ev, mapped));
        onChangeRef.current(mapped);
        setRec(false);
        setStatusMsg(tRef.current('inputconf.recCaptured', { key: mapped }));
        restoreFocus();
      }
    };

    const onBlur = () => {
      setRec(false);
      setStatusMsg(tRef.current('inputconf.recCancelled'));
    };

    const useWin = typeof window !== 'undefined' && typeof window.addEventListener === 'function';
    if (useWin) {
      window.addEventListener('keydown', onKeyDown, true);
      window.addEventListener('blur', onBlur);
    } else if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('keydown', onKeyDown);
    }

    return () => {
      if (useWin) {
        window.removeEventListener('keydown', onKeyDown, true);
        window.removeEventListener('blur', onBlur);
      } else if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
        document.removeEventListener('keydown', onKeyDown);
      }
    };
  }, [isRecording, setRec, restoreFocus]);

  const warningCode = disabled ? null : (getMpvKeyWarning(value) ?? recWarning);
  const displayKey = disabled ? '—' : value ? formatMpvKeyDisplay(value) : '—';

  const pickChip = (chip: MpvQuickPickKey) => {
    capturedValueRef.current = null;
    setRecWarning(null);
    onChange(chip);
    setRec(false);
    setStatusMsg(t('inputconf.recCaptured', { key: chip }));
    restoreFocus();
  };

  return (
    <div class="stack" style={{ gap: '6px' }}>
      <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
        {allowManualInput ? (
          <>
            <input
              id={inputId}
              type="text"
              class="key-mono-input"
              aria-label={t('inputconf.recInputLabel', { label })}
              disabled={disabled || busy}
              placeholder={placeholder || 'Ctrl+k'}
              value={disabled ? '' : value}
              onInput={(e) => {
                capturedValueRef.current = null;
                setRecWarning(null);
                onChange((e.target as HTMLInputElement).value);
              }}
            />
            {!disabled && shouldShowKeyDisplayHint(value) && (
              <span class="badge small key-pill">{formatMpvKeyDisplay(value)}</span>
            )}
          </>
        ) : (
          <code class="badge key-pill">{displayKey}</code>
        )}
        <button
          ref={triggerBtnRef}
          type="button"
          class={isRecording ? 'primary' : ''}
          aria-pressed={isRecording ? 'true' : 'false'}
          disabled={disabled || busy}
          onClick={() => {
            if (isRecording) {
              setRec(false);
              setStatusMsg(t('inputconf.recCancelled'));
              restoreFocus();
            } else {
              capturedValueRef.current = null;
              setRecWarning(null);
              setRec(true);
            }
          }}
        >
          {isRecording ? t('store.kbRecording') : t('store.kbRecord')}
        </button>
      </div>

      <div class="sr-only" role="status" aria-live="polite">
        {isRecording ? t('inputconf.recPrompt') : statusMsg}
      </div>

      {isRecording && (
        <div class="key-recorder-banner stack" style={{ gap: '6px' }}>
          <div class="small">
            <strong>{t('inputconf.recPrompt')}</strong>
          </div>
          <div class="key-chip-row">
            <span class="small muted">{t('inputconf.recQuickPick')}</span>
            {MPV_QUICK_PICK_KEYS.map((chip) => (
              <button
                key={chip}
                type="button"
                class="key-chip"
                title={t(QUICK_PICK_LABELS[chip])}
                onClick={() => pickChip(chip)}
              >
                <span>{chip}</span>
                {chip !== 'ESC' && <span class="muted">· {t(QUICK_PICK_LABELS[chip])}</span>}
              </button>
            ))}
          </div>
        </div>
      )}

      {warningCode && (
        <div class="banner small" role="status" aria-live="polite" style={{ padding: '6px 10px' }}>
          {warningCode === 'shift_space' ? t('inputconf.warnShiftSpace') : t('inputconf.warnShiftDigit')}
        </div>
      )}
    </div>
  );
}
