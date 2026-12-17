import { useState } from "react";
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from "@mui/material";
import { ContentCopyRounded, LockOutlined } from "@mui/icons-material";
import { api, useApi, useNotify } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { t as tr } from "../lib/i18n";
import { HelpDetails } from "./Common";
import { ReceiverDetails } from "./ReceiverDetails";
import { ReceiverWarning } from "./ReceiverSetup";

import {
  callbackSources,
  validRule,
  validBinding,
  issuedCallback,
  isProvider,
  type IssuedCallback,
  type CallbackBinding as Binding,
  type CallbackInfo,
  type Provider,
} from "../lib/callback";
import {
  CallbackGuide,
  CallbackValues,
  CallbackStatus,
  ProviderField,
  RuleField,
} from "./CallbackSetup";
import { drivers, queueFields, type QueueStatus } from "../lib/queues";
type Reply = {
  success: boolean;
  data: CallbackInfo & { enabled: boolean; queue?: QueueStatus };
};

function QueueInfo({ queue }: { queue: QueueStatus }) {
  const fields = drivers.includes(queue.type)
    ? queueFields(queue.type)
    : undefined;
  const problem =
    queue.state === "unavailable" ||
    queue.state === "blocked" ||
    queue.state === "retrying";
  return (
    <Stack spacing={1} sx={{ overflowWrap: "anywhere" }}>
      <Typography variant="body2" fontWeight={600}>
        {queue.mode === "direct" ? tr("队列直读") : tr("源桶回调")} ·{" "}
        {queue.name} {fields?.name}
      </Typography>
      {problem ? (
        <Alert severity="warning">
          {queue.state === "blocked"
            ? tr("事件未能入库，等待重试。")
            : tr("队列连接异常，正在重试。")}
        </Alert>
      ) : (
        queue.state === "starting" && (
          <Typography variant="body2" color="text.secondary">
            {tr("正在连接")}
          </Typography>
        )
      )}
      <HelpDetails summary={tr("队列选项")}>
        <Typography variant="body2">
          {fields?.channel}　{queue.channel}
        </Typography>
        {queue.group && (
          <Typography variant="body2">
            {fields?.group}　{queue.group}
          </Typography>
        )}
        {isProvider(queue.format) && (
          <Typography variant="body2">
            {tr("消息格式")}　{callbackSources()[queue.format].label}
          </Typography>
        )}
      </HelpDetails>
    </Stack>
  );
}
type Action = "create" | "rotate" | "disable";

export function useTaskCallback(id: number, open: boolean) {
  const path = `/api/master/tasks/${id}/callback`;
  const query = useApi<Reply>(open ? path : null, 5000);
  return { ...query, path };
}

export function TaskCallback({
  id,
  query,
}: {
  id: number;
  query: ReturnType<typeof useTaskCallback>;
}) {
  const { path, data: result, error, loading, refresh } = query;
  const notify = useNotify();
  const [rule, setRule] = useState("oss-transfer-" + id);
  const [selected, setSelected] = useState<Provider>("jdcloud");
  const [pending, setPending] = useState(false);
  // Freeze the confirmed binding ID, even if the live task refreshes while
  // the operator is reading the confirmation.
  const [confirm, setConfirm] = useState<{
    action: "rotate" | "disable";
    binding: Binding;
    provider: Provider;
  }>();
  // A successful write is the only response containing a credential. It is
  // held in this dialog only, never the list, a draft or browser storage.
  const [issued, setIssued] = useState<IssuedCallback>();
  const data = result?.data;
  const binding = data?.callback;
  const independent = data?.queue?.mode === "receiver";
  const receiver = independent ? data.queue?.receiver : undefined;
  const valid =
    result?.success === true &&
    isProvider(data?.provider) &&
    typeof data.enabled === "boolean" &&
    data.enabled === Boolean(binding) &&
    !data.path &&
    !data.headerValue &&
    (!independent ||
      (!!receiver &&
        receiver.id === data.queue?.receiverId &&
        isProvider(receiver.provider) &&
        (!binding ||
          (binding.receiverId === receiver.id &&
            receiver.provider === data.provider)))) &&
    (!binding || validBinding(data.provider, binding));
  const provider =
    binding && valid ? data.provider : (receiver?.provider ?? selected);
  const applied =
    !independent ||
    !!(
      valid &&
      receiver?.ready &&
      !receiver.replicas.some((rep) => rep.state === "updating") &&
      issued?.id === binding?.id &&
      !error
    );
  const cannotIssue = pending || (independent && !receiver?.ready);
  const labels = callbackSources();
  async function change(action: Action, previous?: Binding, source = provider) {
    if (pending) return;
    setPending(true);
    try {
      const ruleId =
        action === "disable" || source !== "jdcloud"
          ? undefined
          : (previous?.ruleId ?? rule);
      const res = await api<Reply>(path, {
        method: "POST",
        body: {
          action,
          provider: source === "jdcloud" ? undefined : source,
          ruleId,
          expectedId: previous?.id,
        },
      });
      const next = res?.data;
      if (
        !res?.success ||
        !next ||
        (action !== "disable" && next.provider !== source) ||
        next.enabled !== (action !== "disable")
      )
        throw new Error(tr("回调设置未确认，请刷新。"));
      if (action === "disable") {
        notify(tr("已停用回调，请移除源桶对应规则。"), "warning");
      } else {
        setIssued(issuedCallback(next, source, ruleId, id, receiver));
      }
    } catch (e) {
      notify(
        e instanceof Error ? e.message : tr("回调设置未确认，请刷新。"),
        "error",
      );
    } finally {
      setConfirm(undefined);
      await refresh();
      setPending(false);
    }
  }

  const controls =
    data?.queue?.mode === "direct" ? (
      error && <Alert severity="warning">{error}</Alert>
    ) : (
      <>
        <Stack direction="row" gap={1} alignItems="center" flexWrap="wrap">
          {binding || independent ? (
            <Typography variant="body2" fontWeight={600}>
              {labels[provider].label}
            </Typography>
          ) : valid ? (
            <Box sx={{ minWidth: 0, flex: "1 1 160px" }}>
              <ProviderField
                value={selected}
                onChange={(s) => s && setSelected(s)}
                disabled={pending}
              />
            </Box>
          ) : null}
          {valid && <CallbackStatus binding={binding} provider={provider} />}
        </Stack>
        {error || (!valid && !loading) ? (
          <Alert
            severity="warning"
            action={
              <Button onClick={() => void refresh()}>{tr("刷新")}</Button>
            }
          >
            {error || tr("回调设置未确认，请刷新。")}
          </Alert>
        ) : !valid ? (
          <CircularProgress size={18} />
        ) : binding ? (
          <Stack direction="row" gap={1} alignItems="center" flexWrap="wrap">
            {binding.ruleId ? (
              <Box sx={{ minWidth: 0, flex: "1 1 140px" }}>
                <Typography variant="caption" color="text.secondary">
                  {tr("通知规则 ID")}
                </Typography>
                <Typography
                  component="div"
                  variant="body2"
                  sx={{ overflowWrap: "anywhere" }}
                >
                  {binding.ruleId}
                </Typography>
              </Box>
            ) : (
              <Box sx={{ flex: 1 }} />
            )}
            <Button
              size="small"
              disabled={cannotIssue}
              onClick={() =>
                setConfirm({ action: "rotate", binding, provider })
              }
            >
              {tr("重置地址")}
            </Button>
            <Button
              size="small"
              color="error"
              disabled={pending}
              onClick={() =>
                setConfirm({ action: "disable", binding, provider })
              }
            >
              {tr("停用")}
            </Button>
          </Stack>
        ) : (
          <>
            <Stack
              direction="row"
              gap={1.5}
              alignItems="flex-start"
              flexWrap="wrap"
              sx={{ pt: 0.5 }}
            >
              {provider === "jdcloud" && (
                <Box sx={{ minWidth: 0, flex: "1 1 175px" }}>
                  <RuleField
                    rule={rule}
                    disabled={pending}
                    onChange={setRule}
                  />
                </Box>
              )}
              <Button
                variant="contained"
                disabled={
                  cannotIssue ||
                  (provider === "jdcloud" && !validRule.test(rule))
                }
                loading={pending}
                onClick={() => void change("create")}
              >
                {tr("生成回调地址")}
              </Button>
            </Stack>
            <Stack
              direction="row"
              alignItems="center"
              gap={0.75}
              sx={{ color: "warning.dark" }}
            >
              <LockOutlined sx={{ fontSize: 16 }} />
              <Typography variant="body2">
                {tr("地址仅显示一次，请妥善保管。")}
              </Typography>
            </Stack>
          </>
        )}
        {valid && (
          <HelpDetails summary={tr("源桶通知设置")}>
            <Box sx={{ pt: 1 }}>
              <CallbackGuide
                provider={provider}
                bucket={data.sourceBucket}
                prefix={data.objectKey || data.prefix}
                rule={
                  provider === "jdcloud" ? (binding?.ruleId ?? rule) : undefined
                }
              />
            </Box>
          </HelpDetails>
        )}
      </>
    );
  return (
    <Stack
      spacing={1.5}
      sx={{
        mt: 2,
        pt: 2,
        borderTop: "1px solid",
        borderColor: "divider",
        minWidth: 0,
      }}
    >
      {!independent && data?.queue && <QueueInfo queue={data.queue} />}
      {independent && data.queue ? (
        <ReceiverDetails
          queue={data.queue}
          enabled={data.enabled}
          stale={!!error || !valid}
          refresh={() => void refresh()}
        >
          {controls}
        </ReceiverDetails>
      ) : (
        <>
          {controls}
          <HelpDetails summary={tr("其他接入方式")}>
            <Typography variant="body2" sx={{ mt: 1 }}>
              {tr("将源桶的新增、更新通知转发到此任务。源端删除不影响目标。")}
            </Typography>
            <Box
              component="pre"
              sx={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere", my: 1 }}
            >
              oss-transfer-cli task events {id} --file -
            </Box>
            <Box component="code">POST /api/master/tasks/{id}/events</Box>
          </HelpDetails>
        </>
      )}
      <Dialog
        open={!!confirm}
        onClose={() => !pending && setConfirm(undefined)}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle>
          {confirm?.action === "rotate"
            ? tr("重置回调地址？")
            : tr("停用回调？")}
        </DialogTitle>
        <DialogContent>
          <Typography variant="body2" sx={{ overflowWrap: "anywhere", mb: 1 }}>
            #{id} ·{" "}
            {confirm &&
              (confirm.binding.ruleId || labels[confirm.provider].label)}
          </Typography>
          {independent ? (
            <ReceiverWarning reset={confirm?.action === "rotate"} />
          ) : (
            <Alert severity="warning">
              {confirm?.action === "rotate"
                ? tr("旧地址立即失效，请同步更新源桶通知规则。")
                : tr("不再接收此回调的通知，已入队的事件会保留。")}
            </Alert>
          )}
        </DialogContent>
        <DialogActions>
          <Button disabled={pending} onClick={() => setConfirm(undefined)}>
            {tr("取消")}
          </Button>
          <Button
            variant="contained"
            color="error"
            loading={pending}
            onClick={() =>
              confirm &&
              void change(confirm.action, confirm.binding, confirm.provider)
            }
          >
            {confirm?.action === "rotate" ? tr("重置地址") : tr("停用")}
          </Button>
        </DialogActions>
      </Dialog>
      {issued && (
        <Dialog open maxWidth="sm" fullWidth aria-labelledby="callback-result">
          <DialogTitle id="callback-result">
            {issued.provider === "jdcloud"
              ? tr("京东云回调地址")
              : labels[issued.provider].label + " · " + tr("回调地址")}
          </DialogTitle>
          <DialogContent>
            <Stack spacing={2}>
              <Alert severity="warning">
                {issued.secret
                  ? tr("密钥仅显示一次，请妥善保管。")
                  : tr("地址仅显示一次，请妥善保管。")}
                {!issued.url.startsWith("https://") &&
                  " " + tr("当前为 HTTP，建议改用 HTTPS。")}
              </Alert>
              {!applied ? (
                <Typography variant="body2">{tr("等待副本就绪")}</Typography>
              ) : issued.secret || independent ? (
                <CallbackValues issued={issued} />
              ) : (
                <Box
                  component="code"
                  sx={{
                    p: 1.5,
                    borderRadius: 2,
                    bgcolor: "action.hover",
                    overflowWrap: "anywhere",
                    userSelect: "all",
                  }}
                >
                  {issued.url}
                </Box>
              )}
              <CallbackGuide
                provider={issued.provider}
                bucket={issued.source}
                prefix={issued.prefix}
                rule={issued.ruleId}
              />
            </Stack>
          </DialogContent>
          <DialogActions>
            <Button onClick={() => setIssued(undefined)}>{tr("关闭")}</Button>
            {!issued.secret && !independent && (
              <Button
                variant="contained"
                startIcon={<ContentCopyRounded />}
                onClick={() =>
                  void copyText(issued.url).then(
                    () => notify(tr("已复制。")),
                    () =>
                      notify(tr("复制失败，请选择文本后手动复制。"), "error"),
                  )
                }
              >
                {tr("复制地址")}
              </Button>
            )}
          </DialogActions>
        </Dialog>
      )}
    </Stack>
  );
}
