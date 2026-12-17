import { useEffect, useRef, useState } from "react";
import {
  Alert,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from "@mui/material";
import { LockOutlined } from "@mui/icons-material";
import { api, useApi, useNotify } from "../lib/api";
import {
  callbackSources,
  discardDraft,
  draftPattern,
  validBinding,
  draftPath,
  issuedCallback,
  validRule,
  type CallbackInfo,
  type IssuedCallback,
} from "../lib/callback";
import { t as tr } from "../lib/i18n";
import type { TransferForm } from "../lib/transferDraft";
import {
  CallbackStatus,
  CallbackValues,
  ProviderField,
  RuleField,
} from "./CallbackSetup";
import { QueueDetails, QueueSetup } from "./QueueSetup";
import { ReceiverAddress, ReceiverWarning } from "./ReceiverSetup";
import type { QueueCatalog } from "../lib/queues";

type DraftResponse = {
  success: boolean;
  data: CallbackInfo & {
    expiresAt?: string;
    taskId?: number;
    pending: number;
    replaces?: string;
  };
};
// Removing a callback is destructive. Source edits and clearing the form
// must go through the same explicit confirmation as the remove button.
export function RemoveDraftDialog({
  id,
  receiver,
  onCancel,
  onRemoved,
}: {
  id?: string;
  receiver?: boolean;
  onCancel: () => void;
  onRemoved: () => void;
}) {
  const notify = useNotify();
  const [pending, setPending] = useState(false);
  const writing = useRef(false);
  async function remove() {
    if (!id || writing.current) return;
    writing.current = true;
    setPending(true);
    try {
      await discardDraft(id);
      onRemoved();
    } catch (e) {
      notify(
        e instanceof Error ? e.message : tr("回调设置未确认，请刷新。"),
        "error",
      );
    } finally {
      writing.current = false;
      setPending(false);
    }
  }
  return (
    <Dialog
      open={!!id}
      onClose={() => !pending && onCancel()}
      maxWidth="xs"
      fullWidth
    >
      <DialogTitle>{tr("移除回调？")}</DialogTitle>
      <DialogContent>
        {receiver ? (
          <ReceiverWarning reset={false} removeDraft />
        ) : (
          <Alert severity="warning">
            {tr("旧地址立即失效，暂存的事件将清空。")}
          </Alert>
        )}
      </DialogContent>
      <DialogActions>
        <Button disabled={pending} onClick={onCancel}>
          {tr("取消")}
        </Button>
        <Button
          disabled={!id}
          loading={pending}
          color="error"
          variant="contained"
          onClick={() => void remove()}
        >
          {tr("移除回调")}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

function matchesSource(data: CallbackInfo, form: TransferForm) {
  return (
    data.provider === form.callbackProvider &&
    data.receiverId === form.queue?.receiverId &&
    data.sourceS3Alias === form.sourceAlias &&
    data.sourceBucket === form.sourceBucket.trim() &&
    (data.prefix ?? "") ===
      (form.sourceMode === "prefix" ? form.sourceSelection : "") &&
    (data.objectKey ?? "") ===
      (form.sourceMode === "object" ? form.sourceSelection : "")
  );
}

export function CreateCallback({
  catalog,
  form,
  onChange,
  sourceValid,
  onBound,
  disabled,
}: {
  form: TransferForm;
  catalog: QueueCatalog;
  onChange: (patch: Partial<TransferForm>) => void;
  sourceValid: boolean;
  onBound: (task: number) => void;
  disabled: boolean;
}) {
  const direct = form.queue?.mode === "direct";
  const independent = form.queue?.mode === "receiver";
  const receiver = independent ? catalog.receiver : undefined;
  const provider = form.callbackProvider;
  const id = form.callbackDraftId;
  const rule = form.callbackRuleId ?? "";
  const prefix = form.sourceMode === "prefix" ? form.sourceSelection : "";
  const objectKey = form.sourceMode === "object" ? form.sourceSelection : "";
  const bucket = form.sourceBucket.trim();
  const [removing, setRemoving] = useState(false);
  const [issued, setIssued] = useState<IssuedCallback>();
  const [pending, setPending] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState("");
  const alive = useRef(true);
  const writing = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const {
    data: live,
    error: statusError,
    refresh,
  } = useApi<DraftResponse>(
    id ? draftPath + "/" + id + "?recover=1" : null,
    independent ? 2000 : 5000,
  );
  const binding =
    live?.data.callback?.id === id ? live?.data.callback : undefined;
  const owner = live?.data.taskId;
  useEffect(() => {
    if (
      !disabled &&
      id &&
      binding &&
      live?.data.provider === provider &&
      owner &&
      Number.isSafeInteger(owner) &&
      owner > 0
    )
      onBound(owner);
  }, [disabled, id, binding, live, provider, owner, onBound]);
  // Only a successful issuance has the secret. Recover a committed rotation
  // with its metadata after a page reload or a lost HTTP response.
  useEffect(() => {
    const next = live?.data;
    const callback = next?.callback;
    if (
      !id ||
      !provider ||
      disabled ||
      pending ||
      !live?.success ||
      !next ||
      next.replaces !== id ||
      !callback ||
      !draftPattern.test(callback.id) ||
      callback.id === id ||
      !validBinding(provider, callback) ||
      !matchesSource(next, form) ||
      next.taskId ||
      (rule && callback.ruleId !== rule)
    )
      return;
    setIssued(undefined);
    setError("");
    setConfirm(false);
    setRemoving(false);
    onChange({ callbackDraftId: callback.id, callbackRuleId: callback.ruleId });
  }, [id, provider, form, rule, live, disabled, pending, onChange]);
  const current =
    issued && issued.id === id && !live?.data.replaces ? issued : undefined;
  const ready =
    sourceValid &&
    bucket &&
    (form.sourceMode === "all" || form.sourceSelection);
  const header = provider && callbackSources()[provider].auth === "header";
  const disabledField = disabled || pending || !!id;
  async function issue(rotate: boolean) {
    if (
      !provider ||
      !ready ||
      writing.current ||
      disabled ||
      pending ||
      direct ||
      ((!rotate || independent) && !catalog.ready) ||
      (rotate ? !confirm || !id : !!id)
    )
      return;
    writing.current = true;
    setPending(true);
    setError("");
    try {
      const source = {
        sourceS3Alias: form.sourceAlias,
        sourceBucket: bucket,
        prefix,
        objectKey,
      };
      const res = await api<DraftResponse>(
        rotate ? draftPath + "/" + id + "/rotate" : draftPath,
        {
          method: "POST",
          body: rotate
            ? {}
            : {
                ...source,
                provider,
                receiverId: receiver?.id,
                ruleId: rule || undefined,
              },
        },
      );
      const next = res.data;
      if (
        !res.success ||
        !matchesSource(next, form) ||
        (rotate && next.callback?.id === id)
      )
        throw new Error(tr("回调设置未确认，请刷新。"));
      const address = issuedCallback(next, provider, rule, undefined, receiver);
      // Changing source, leaving sync, or switching tabs unmounts this form.
      // A late response can never attach to the new source.
      if (!alive.current) {
        if (!rotate) await discardDraft(address.id);
        return;
      }
      setIssued(address);
      onChange({ callbackDraftId: address.id, callbackRuleId: address.ruleId });
    } catch (e) {
      if (alive.current) {
        setError(
          e instanceof Error ? e.message : tr("回调设置未确认，请刷新。"),
        );
        if (rotate) void refresh();
      }
    } finally {
      writing.current = false;
      if (alive.current) {
        setPending(false);
        setConfirm(false);
      }
    }
  }
  const generate = !id && (
    <Button
      variant="outlined"
      type="button"
      loading={pending}
      disabled={
        disabledField ||
        !catalog.ready ||
        !provider ||
        !ready ||
        (!!rule && !validRule.test(rule))
      }
      onClick={() => void issue(false)}
    >
      {tr("生成回调地址")}
    </Button>
  );
  const safety = (
    <Stack
      direction="row"
      gap={0.75}
      alignItems="center"
      sx={{ color: "warning.dark", flex: "1 1 210px" }}
    >
      <LockOutlined sx={{ fontSize: 16 }} />
      <Typography variant="body2">
        {header
          ? tr("请勿泄露密钥。未提交的地址 24 小时后失效。")
          : tr("请勿泄露地址。未提交的地址 24 小时后失效。")}
        {current &&
          !current.url.startsWith("https://") &&
          " " + tr("当前为 HTTP，建议改用 HTTPS。")}
      </Typography>
    </Stack>
  );
  return (
    <Stack
      spacing={1.25}
      data-testid="create-callback"
      sx={{ gridColumn: "1 / -1", minWidth: 0 }}
    >
      <QueueSetup
        form={form}
        onChange={onChange}
        disabled={disabled || pending}
        catalog={catalog}
        receiverAction={generate}
      >
        <ProviderField
          optional={!form.queue}
          disabled={disabled || pending}
          readOnly={!!id}
          value={provider ?? ""}
          onChange={(p) =>
            onChange({
              callbackProvider: p || undefined,
              callbackRuleId: undefined,
              callbackDraftId: undefined,
            })
          }
        />
        {provider === "jdcloud" && (
          <RuleField
            rule={rule}
            optional
            disabled={disabled || pending}
            readOnly={!!id}
            onChange={(v) => onChange({ callbackRuleId: v })}
          />
        )}
        {id ? (
          <Button
            type="button"
            disabled={disabled || pending || !ready}
            onClick={() => setConfirm(true)}
          >
            {tr("重置地址")}
          </Button>
        ) : (
          generate
        )}
      </QueueSetup>
      {!independent && !direct && provider && !ready && !id && (
        <Typography variant="caption" color="text.secondary">
          {!sourceValid || !bucket
            ? tr("请选择源存储连接并填写源存储桶。")
            : tr("请填写源对象前缀或对象 Key。")}
        </Typography>
      )}
      {!direct && error && <Alert severity="error">{error}</Alert>}
      {direct && id && statusError && (
        <Alert severity="warning">{statusError}</Alert>
      )}
      {independent && provider && id && (
        <>
          <ReceiverAddress
            key={id}
            issued={current}
            provider={provider}
            binding={binding}
            rule={rule}
            ready={
              binding &&
              catalog.bound &&
              live?.success &&
              !live.data.receiverUpdating &&
              matchesSource(live.data, form)
                ? (live.data.receiverReady ?? 0)
                : 0
            }
            error={statusError || catalog.directory.error || undefined}
            disabled={disabled || pending}
            onRotate={() => setConfirm(true)}
            onRemove={() => setRemoving(true)}
          />
          <Stack direction="row">{safety}</Stack>
        </>
      )}
      {!independent && !direct && provider && id && (
        <>
          <Stack
            direction="row"
            gap={1}
            justifyContent="space-between"
            alignItems="center"
            flexWrap="wrap"
          >
            <Typography variant="body2" fontWeight={600}>
              {tr("回调地址")}
            </Typography>
            {!statusError && (
              <CallbackStatus
                binding={
                  binding ?? { id, ruleId: rule, accepted: 0, ignored: 0 }
                }
                provider={provider}
              />
            )}
          </Stack>
          {statusError && <Alert severity="warning">{statusError}</Alert>}
          {current && !statusError ? (
            <CallbackValues issued={current} />
          ) : (
            !statusError && (
              <Typography variant="body2" color="text.secondary">
                {tr("已生成。未保存地址或密钥时，请重置。")}
              </Typography>
            )
          )}
          <Stack
            direction="row"
            alignItems="center"
            justifyContent="space-between"
            gap={1}
            flexWrap="wrap"
          >
            {safety}
            <Button
              type="button"
              color="error"
              size="small"
              disabled={disabled || pending}
              onClick={() => setRemoving(true)}
            >
              {tr("移除回调")}
            </Button>
          </Stack>
        </>
      )}
      <QueueDetails
        key={[form.queue?.connectionId, form.queue?.mode].join(":")}
        form={form}
        onChange={onChange}
        catalog={catalog}
        disabled={disabled || pending}
      />
      <RemoveDraftDialog
        receiver={independent}
        id={removing ? id : undefined}
        onCancel={() => setRemoving(false)}
        onRemoved={() => {
          setRemoving(false);
          setIssued(undefined);
          onChange({
            callbackProvider: independent ? provider : undefined,
            callbackDraftId: undefined,
            callbackRuleId: undefined,
          });
        }}
      />
      <Dialog
        open={confirm}
        onClose={() => !pending && setConfirm(false)}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle>{tr("重置回调地址？")}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" sx={{ mb: 1.5 }}>
            {tr("已收到的事件会保留。")}
          </Typography>
          {independent ? (
            <ReceiverWarning reset />
          ) : (
            <Alert severity="warning">
              {header
                ? tr("旧地址和密钥立即失效，请更新源桶通知。")
                : tr("旧地址立即失效，请更新源桶通知。")}
            </Alert>
          )}
        </DialogContent>
        <DialogActions>
          <Button disabled={pending} onClick={() => setConfirm(false)}>
            {tr("取消")}
          </Button>
          <Button
            variant="contained"
            disabled={
              !confirm || disabled || !id || (independent && !catalog.ready)
            }
            loading={pending}
            onClick={() => void issue(true)}
          >
            {tr("重置地址")}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
