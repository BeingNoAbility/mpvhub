import { useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { ModalDialog } from '../../shared/Controls';
import { IconShield } from '../../shared/Icons';
import { formatMpvBindingLine } from './inputConfHelpers';
import type { HighRiskConfirmPayload } from './inputConfTypes';

export interface HighRiskConfirmModalProps {
  payload: HighRiskConfirmPayload;
  busy: boolean;
  onClose: () => void;
  onConfirm: () => void;
}

export function HighRiskConfirmModal({ payload, busy, onClose, onConfirm }: HighRiskConfirmModalProps) {
  const { t } = useI18n();
  const [ack, setAck] = useState(false);

  return (
    <ModalDialog
      labelledBy="ic-hr-title"
      canClose={!busy}
      onClose={onClose}
      style={{ borderColor: 'var(--err)' }}
    >
      <div class="row between">
        <div class="row" style={{ gap: '8px' }}>
          <span class="badge err">
            <IconShield size={12} />
            {t('inputconf.highRiskBadge')}
          </span>
          <h3 id="ic-hr-title" style={{ margin: 0 }}>
            {t('inputconf.hrTitle')}
          </h3>
        </div>
        <button type="button" class="ghost small" disabled={busy} onClick={onClose}>
          {t('common.close')}
        </button>
      </div>
      <div class="banner err small" role="alert">
        {t('inputconf.hrLead')}
      </div>
      <div class="stack" style={{ gap: '8px' }}>
        {payload.highRiskChanges.map((item, idx) => (
          <div key={idx} class="card inset ic-hr-card stack" style={{ gap: '5px' }}>
            <div class="row between">
              <span class="badge">
                {item.lineNo && item.lineNo > 0
                  ? t('inputconf.lineBadge', { line: item.lineNo })
                  : t('inputconf.hrLineEof')}
              </span>
              {(item.risk.verbs?.length || 0) > 0 && (
                <span class="badge err">
                  {t('inputconf.hrVerbs', { verbs: (item.risk.verbs || []).join(', ') })}
                </span>
              )}
            </div>
            <code style={{ wordBreak: 'break-all' }}>
              {formatMpvBindingLine(item.key, item.section, item.command)}
            </code>
            {(item.risk.reasons || []).map((reason, rIdx) => (
              <div key={rIdx} class="small muted">
                • {reason}
              </div>
            ))}
          </div>
        ))}
      </div>
      <label
        htmlFor="ic-hr-ack-check"
        class="row small"
        style={{ flexWrap: 'nowrap', alignItems: 'flex-start', gap: '8px' }}
      >
        <input
          id="ic-hr-ack-check"
          type="checkbox"
          checked={ack}
          disabled={busy}
          onChange={(e) => setAck((e.target as HTMLInputElement).checked)}
          style={{ width: 'auto', flexShrink: 0, marginTop: '2px' }}
        />
        <span>{t('inputconf.hrCheckLabel')}</span>
      </label>
      <div class="row between modal-footer-sticky">
        <button type="button" disabled={busy} onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button type="button" class="danger" disabled={busy || !ack} onClick={onConfirm}>
          {busy ? t('common.saving') : t('inputconf.hrConfirmBtn')}
        </button>
      </div>
    </ModalDialog>
  );
}
