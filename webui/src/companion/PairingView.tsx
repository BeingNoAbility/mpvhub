import { useState } from 'preact/hooks';
import { LocaleSwitcher, useI18n } from '../i18n';
import { ThemeSwitcher } from '../shared/theme';
import { type CompanionDefaults, pairWithCode } from './api';
import { formatPairError } from './companionTypes';

export interface PairingViewProps {
  pairErr: string;
  onSetPairErr: (err: string) => void;
  onPaired: (defaults: CompanionDefaults) => Promise<void>;
}

export function PairingView({ pairErr, onSetPairErr, onPaired }: PairingViewProps) {
  const { t } = useI18n();
  const [pairCode, setPairCode] = useState('');
  const [pairBusy, setPairBusy] = useState(false);

  const handlePairSubmit = async (e: Event) => {
    e.preventDefault();
    if (pairBusy) return;
    const cleaned = pairCode.trim();
    if (!/^\d{6}$/.test(cleaned)) {
      onSetPairErr(t('comp.pairNeedSixDigits'));
      return;
    }
    setPairBusy(true);
    onSetPairErr('');
    try {
      const r = await pairWithCode(cleaned);
      if (!r.ok) {
        onSetPairErr(formatPairError(r.error, r.attemptsRemaining, r.status));
        return;
      }
      setPairCode('');
      await onPaired(r);
    } catch (err) {
      onSetPairErr(t('comp.pairNetErr', { msg: (err as Error).message }));
    } finally {
      setPairBusy(false);
    }
  };

  return (
    <div style={{ maxWidth: '420px', margin: '64px auto', padding: '0 16px' }}>
      <form class="card stack" onSubmit={handlePairSubmit}>
        <div class="row between">
          <h2 style={{ margin: 0 }}>{t('comp.pairTitle')}</h2>
          <div class="row" style={{ gap: '6px', flexWrap: 'nowrap' }}>
            <ThemeSwitcher compact />
            <LocaleSwitcher compact />
          </div>
        </div>
        <div class="small muted">{t('comp.pairDesc')}</div>
        {pairErr && (
          <div class="banner err small" role="alert">
            {pairErr}
          </div>
        )}
        <input
          type="text"
          aria-label={t('comp.pairPlaceholder')}
          inputMode="numeric"
          autoComplete="one-time-code"
          pattern="[0-9]{6}"
          placeholder={t('comp.pairPlaceholder')}
          maxLength={6}
          disabled={pairBusy}
          value={pairCode}
          onInput={(e) => {
            const digits = (e.target as HTMLInputElement).value.replace(/\D/g, '').slice(0, 6);
            setPairCode(digits);
            if (pairErr) onSetPairErr('');
          }}
          style={{
            fontSize: pairCode ? '20px' : '15px',
            letterSpacing: pairCode ? '6px' : 'normal',
            minHeight: '48px',
            textAlign: 'center',
          }}
        />
        <button type="submit" class="primary" disabled={pairBusy}>
          {pairBusy ? t('common.working') : t('comp.pairSubmit')}
        </button>
      </form>
    </div>
  );
}
