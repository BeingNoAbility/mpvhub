import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import type { FileRevision } from '../../shared/types';
import {
  commitInputConfEdits,
  fetchInputConf,
  parseInputConfError,
  rollbackInputConfSnapshot,
  stageInputConfEdits,
} from './inputConfApi';
import { formatCommitBanner, type WorkingUserBinding } from './inputConfHelpers';
import type {
  BindingEdit,
  HighRiskConfirmPayload,
  InputConfConflict,
  InputConfStateResp,
  StageInputConfResp,
} from './inputConfTypes';

export function useInputConfController(inputConfVersion: number) {
  const { t } = useI18n();
  const [data, setData] = useState<InputConfStateResp | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [showSnaps, setShowSnaps] = useState(false);
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);
  const [editsByLine, setEditsByLine] = useState<Record<number, BindingEdit>>({});
  const [newEdits, setNewEdits] = useState<Array<{ draftId: string; edit: BindingEdit }>>([]);
  const [staged, setStaged] = useState<StageInputConfResp | null>(null);
  const [conflict, setConflict] = useState<InputConfConflict | null>(null);
  const [highRiskConfirm, setHighRiskConfirm] = useState<HighRiskConfirmPayload | null>(null);

  const nextNewSeqRef = useRef(1);
  const tRef = useRef(t);
  tRef.current = t;

  const pendingEdits = useMemo<BindingEdit[]>(
    () => [...Object.values(editsByLine), ...newEdits.map((n) => n.edit)],
    [editsByLine, newEdits],
  );
  const pendingCountRef = useRef(0);
  pendingCountRef.current = pendingEdits.length;

  const loadState = useCallback(async (silent = false) => {
    if (!silent) {
      setLoading(true);
      setMsg(null);
    }
    setStaged(null);
    setConflict(null);
    setHighRiskConfirm(null);
    try {
      const resp = await fetchInputConf();
      setData(resp);
      if (!silent) {
        setEditsByLine({});
        setNewEdits([]);
      }
    } catch (e) {
      setMsg({ kind: 'err', text: tRef.current('inputconf.loadErr', { msg: (e as Error).message }) });
    } finally {
      if (!silent) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadState(false);
  }, [loadState]);

  useEffect(() => {
    if (inputConfVersion > 0 && pendingCountRef.current === 0) void loadState(true);
  }, [inputConfVersion, loadState]);

  const upsertEdit = (opts: {
    draftId: string | null;
    lineNo: number;
    key: string;
    command: string;
    section?: string;
    comment?: string;
  }) => {
    const edit: BindingEdit = {
      op: 'upsert',
      lineNo: opts.lineNo,
      section: opts.section || '',
      key: opts.key,
      command: opts.command,
      comment: opts.comment || '',
    };
    if (opts.lineNo > 0) {
      setEditsByLine((prev) => ({ ...prev, [opts.lineNo]: edit }));
      return;
    }
    if (opts.draftId?.startsWith('new-')) {
      setNewEdits((prev) => prev.map((n) => (n.draftId === opts.draftId ? { ...n, edit } : n)));
      return;
    }
    setNewEdits((prev) => [...prev, { draftId: `new-${nextNewSeqRef.current++}`, edit }]);
  };

  const resetDraftIds = (draftIds: string[]) => {
    const removeNew = new Set(draftIds.filter((id) => id.startsWith('new-')));
    if (removeNew.size > 0) setNewEdits((prev) => prev.filter((n) => !removeNew.has(n.draftId)));
    const lines = draftIds
      .filter((id) => id.startsWith('line-'))
      .map((id) => Number(id.slice(5)))
      .filter((n) => n > 0);
    if (lines.length > 0) {
      setEditsByLine((prev) => {
        const next = { ...prev };
        for (const ln of lines) next[ln] = { op: 'delete', lineNo: ln };
        return next;
      });
    }
  };

  const undoRow = (row: WorkingUserBinding) => {
    if (row.draftId.startsWith('new-')) {
      setNewEdits((prev) => prev.filter((n) => n.draftId !== row.draftId));
    } else if (row.lineNo > 0) {
      setEditsByLine((prev) => {
        const next = { ...prev };
        delete next[row.lineNo];
        return next;
      });
    }
  };

  const runStage = async () => {
    if (pendingEdits.length === 0) return;
    setBusy(true);
    setMsg(null);
    setConflict(null);
    setHighRiskConfirm(null);
    try {
      setStaged(await stageInputConfEdits(pendingEdits));
    } catch (e) {
      const p = parseInputConfError(e);
      setMsg({
        kind: 'err',
        text:
          p.kind === 'managed_anchor_protected'
            ? t('inputconf.errAnchorProtected')
            : t('inputconf.stageErr', { msg: p.message }),
      });
    } finally {
      setBusy(false);
    }
  };

  const runCommit = async (opts?: { overrideRev?: FileRevision; acknowledgeHighRisk?: boolean }) => {
    if (!data) return;
    setBusy(true);
    setMsg(null);
    setConflict(null);
    try {
      const res = await commitInputConfEdits({
        edits: pendingEdits,
        expectedRevision: opts?.overrideRev ?? data.fileRevision,
        acknowledgeHighRisk: opts?.acknowledgeHighRisk,
      });
      setData(res);
      setEditsByLine({});
      setNewEdits([]);
      setStaged(null);
      setHighRiskConfirm(null);
      setMsg({ kind: 'ok', text: formatCommitBanner(res, t) });
    } catch (e) {
      const p = parseInputConfError(e);
      if (p.kind === 'managed_anchor_protected')
        setMsg({ kind: 'err', text: t('inputconf.errAnchorProtected') });
      else if (p.kind === 'cas_conflict' && p.conflict) setConflict(p.conflict);
      else if (p.kind === 'high_risk_required') {
        setHighRiskConfirm({ error: p.message, highRiskChanges: p.highRiskChanges || [] });
      } else if (p.kind === 'dry_run_failed' && p.dryRun) {
        setStaged((prev) =>
          prev ? { ...prev, dryRun: p.dryRun } : { ok: false, diff: '', dryRun: p.dryRun },
        );
        setMsg({ kind: 'err', text: t('mpvconf.dryRunBlocked') });
      } else setMsg({ kind: 'err', text: t('inputconf.commitErr', { msg: p.message }) });
    } finally {
      setBusy(false);
    }
  };

  const runRollback = async (snapshotId: string) => {
    setBusy(true);
    setMsg(null);
    try {
      setData(await rollbackInputConfSnapshot(snapshotId));
      setEditsByLine({});
      setNewEdits([]);
      setShowSnaps(false);
      setMsg({ kind: 'ok', text: t('inputconf.rollbackOk', { id: snapshotId }) });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  return {
    data,
    loading,
    busy,
    showSnaps,
    setShowSnaps,
    msg,
    editsByLine,
    newEdits,
    pendingEdits,
    staged,
    setStaged,
    conflict,
    setConflict,
    highRiskConfirm,
    setHighRiskConfirm,
    loadState,
    upsertEdit,
    resetDraftIds,
    undoRow,
    discardAll: () => {
      setEditsByLine({});
      setNewEdits([]);
      setMsg({ kind: 'ok', text: t('inputconf.draftDiscarded') });
    },
    runStage,
    runCommit,
    runRollback,
  };
}
