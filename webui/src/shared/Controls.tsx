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
      aria-checked={checked}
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
      {(labelOn || labelOff) && (
        <span class="toggle-label">{checked ? labelOn : labelOff}</span>
      )}
    </button>
  );
}
