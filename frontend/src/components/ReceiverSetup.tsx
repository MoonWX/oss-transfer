import { useState, type ReactNode } from "react";
import {
  Alert,
  Box,
  Button,
  IconButton,
  Menu,
  MenuItem,
  Stack,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  ContentCopyRounded,
  DnsOutlined,
  MoreVertRounded,
} from "@mui/icons-material";
import { useNotify } from "../lib/api";
import { copyText } from "../lib/clipboard";
import { t as tr } from "../lib/i18n";
import {
  callbackStatus,
  type CallbackBinding,
  type IssuedCallback,
  type Provider,
} from "../lib/callback";
import {
  queueFields,
  receiverMatches,
  type QueueCatalog,
  type QueueBinding,
  type QueueProfile,
} from "../lib/queues";
import type { TransferForm } from "../lib/transferDraft";
import { CallbackValues } from "./CallbackSetup";
import SelectField from "./SelectField";

export function StatusDot({
  color,
  children,
}: {
  color: string;
  children: ReactNode;
}) {
  return (
    <Box
      component="span"
      sx={{
        display: "inline-flex",
        gap: 0.85,
        alignItems: "center",
        color,
        fontWeight: 550,
        fontSize: 13,
        "&::before": {
          content: '""',
          width: 7,
          height: 7,
          flexShrink: 0,
          borderRadius: "50%",
          bgcolor: "currentColor",
        },
      }}
    >
      {children}
    </Box>
  );
}
export function ReadyLabel({ ready, total }: { ready: number; total: number }) {
  return (
    <StatusDot
      color={
        ready === total ? "success.main" : ready ? "warning.main" : "error.main"
      }
    >
      {tr("{ready}/{total} 就绪", { ready, total })}
    </StatusDot>
  );
}
export function ReceiverPicker({
  form,
  catalog,
  disabled,
  onChange,
  action,
}: {
  form: TransferForm;
  catalog: QueueCatalog;
  disabled: boolean;
  onChange: (v: Partial<TransferForm>) => void;
  action?: ReactNode;
}) {
  const { directory, receiver, profiles, bound } = catalog;
  const waiting = catalog.loading || directory.loading;
  const problem =
    catalog.error ||
    directory.error ||
    (!catalog.available && !catalog.loading
      ? tr("Master 未安装队列组件。")
      : "");
  const groups = catalog.receivers.filter((g) => receiverMatches(g, form));
  const needsSource = !form.sourceAlias || !form.sourceBucket.trim();
  const placeholder = waiting
    ? tr("加载中")
    : needsSource
      ? tr("请先选择源桶")
      : groups.length
        ? tr("选择接收器")
        : tr("没有匹配的接收器");
  return (
    <>
      <Stack
        direction={{ xs: "column", sm: "row" }}
        alignItems={{ sm: "center" }}
        gap={1.5}
      >
        <SelectField
          label={tr("接收器")}
          fullWidth
          size="small"
          disabled={disabled || !!problem || !groups.length}
          sx={{
            minWidth: 0,
            flex: "1 1 auto",
            "& .MuiSelect-select": { display: "flex", alignItems: "center" },
          }}
          value={bound ? receiver?.id : ""}
          slotProps={{
            inputLabel: { shrink: true },
            select: { displayEmpty: true },
          }}
          onChange={(e) => {
            const g = groups.find((x) => x.id === e.target.value);
            if (g?.ready)
              onChange({
                queue: { ...g.queue },
                callbackProvider: g.provider,
                callbackRuleId: undefined,
              });
          }}
        >
          <MenuItem value="" disabled sx={{ display: "none" }}>
            {placeholder}
          </MenuItem>
          {groups.map((g) => {
            const profile = profiles.find((p) => p.id === g.queue.connectionId);
            return (
              <MenuItem key={g.id} value={g.id} disabled={!g.ready}>
                <Stack
                  component="span"
                  direction="row"
                  alignItems="center"
                  gap={1}
                  sx={{
                    minWidth: 0,
                    width: "100%",
                    containerType: "inline-size",
                  }}
                >
                  <DnsOutlined sx={{ color: "text.secondary", fontSize: 18 }} />
                  <Typography
                    component="span"
                    noWrap
                    sx={{ flex: 1, fontSize: "inherit" }}
                  >
                    {g.name}
                  </Typography>
                  {profile && (
                    <Typography
                      component="span"
                      variant="caption"
                      color="text.secondary"
                      sx={{
                        mr: 0.5,
                        "@container (max-width: 315px)": { display: "none" },
                      }}
                    >
                      {queueFields(profile.type).name}
                    </Typography>
                  )}
                  <Box
                    component="span"
                    sx={{
                      "@container (max-width: 182px)": { display: "none" },
                    }}
                  >
                    <ReadyLabel ready={g.ready} total={g.replicas.length} />
                  </Box>
                </Stack>
              </MenuItem>
            );
          })}
        </SelectField>
        {action && (
          <Box
            sx={{
              flexShrink: 0,
              "& button": {
                width: { xs: "100%", sm: "auto" },
                whiteSpace: "nowrap",
              },
            }}
          >
            {action}
          </Box>
        )}
      </Stack>
      {problem ? (
        <Alert
          severity="warning"
          action={
            <Button
              onClick={() =>
                void Promise.all([directory.refresh(), catalog.refresh()])
              }
            >
              {tr("重试")}
            </Button>
          }
        >
          {problem}
        </Alert>
      ) : !waiting && form.queue?.receiverId && !bound ? (
        <Alert severity="warning">
          {tr("接收器或源范围已变更，请重新选择。")}
        </Alert>
      ) : !waiting && !needsSource && !groups.length ? (
        <Typography variant="body2" color="text.secondary">
          {tr("请核对事件来源、源桶和前缀，或联系管理员注册接收器。")}
        </Typography>
      ) : bound && receiver && receiver.ready < receiver.replicas.length ? (
        <Alert severity="warning">
          {receiver.ready
            ? tr("部分副本不可用，请检查负载均衡的健康检查。")
            : tr("暂无可用副本，回调可能漏收。")}
        </Alert>
      ) : null}
    </>
  );
}

export function ReceiverOptions({
  profile,
  queue,
  children,
}: {
  profile: Pick<QueueProfile, "name" | "type">;
  queue: Pick<
    QueueBinding,
    "channel" | "group" | "quarantine" | "subject" | "field"
  >;
  children?: ReactNode;
}) {
  const fields = queueFields(profile.type);
  return (
    <Stack spacing={0.7} sx={{ minWidth: 0, pt: 1, overflowWrap: "anywhere" }}>
      {[
        [tr("队列连接"), fields.name + " · " + profile.name],
        [fields.channel, queue.channel],
        [
          fields.group,
          queue.group || (fields.group ? tr("自动生成") : undefined),
        ],
        [tr("消息字段"), queue.field],
        ["Subject", queue.subject],
        [tr("隔离队列"), queue.quarantine],
      ].map(([label, value]) =>
        label && value ? (
          <Box
            key={label}
            sx={{
              display: "grid",
              gridTemplateColumns: "minmax(74px,28%) minmax(0,1fr)",
              gap: 1,
            }}
          >
            <Typography variant="body2" color="text.secondary">
              {label}
            </Typography>
            <Typography variant="body2" component="code">
              {value}
            </Typography>
          </Box>
        ) : null,
      )}
      {children}
      <Typography variant="caption" color="warning.main">
        {fields.group
          ? tr("与其他任务共用消费组可能漏收事件。")
          : tr("与其他任务共用队列可能漏收事件。")}
      </Typography>
    </Stack>
  );
}

export function ReceiverWarning({
  reset,
  removeDraft = false,
}: {
  reset: boolean;
  removeDraft?: boolean;
}) {
  return (
    <Alert severity="warning">
      {reset
        ? tr("请更新源桶通知。副本同步后旧凭据失效。")
        : removeDraft
          ? tr("此地址不再绑定任务。已入队的事件不会随新地址同步。")
          : tr("不再接收此回调的通知，已入队的事件会保留。")}{" "}
      {tr("离线副本最长 24 小时仍可能接受旧凭据。")}
    </Alert>
  );
}

export function ReceiverAddress({
  issued,
  provider,
  rule,
  binding,
  ready,
  disabled,
  onRotate,
  onRemove,
  error,
}: {
  issued?: IssuedCallback;
  provider: Provider;
  rule?: string;
  binding?: CallbackBinding;
  ready: number;
  disabled: boolean;
  onRotate: () => void;
  onRemove: () => void;
  error?: string;
}) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const notify = useNotify();
  const confirmed = binding?.confirmedAt || binding?.accepted;
  const status = error
    ? tr("状态未知")
    : !ready
      ? tr("等待副本就绪")
      : confirmed
        ? tr("已验证")
        : provider === "jdcloud" || provider === "azure"
          ? tr("等待验证")
          : callbackStatus(binding, provider);
  return (
    <Stack spacing={1} sx={{ minWidth: 0 }}>
      <Stack direction="row" alignItems="center" gap={0.75}>
        <Typography variant="body2" fontWeight={600} sx={{ flex: 1 }}>
          {tr("回调地址")}
        </Typography>
        <StatusDot
          color={
            error
              ? "text.secondary"
              : ready && confirmed
                ? "success.main"
                : "warning.main"
          }
        >
          {status}
        </StatusDot>
        <IconButton
          size="small"
          aria-label={tr("回调操作")}
          aria-haspopup="menu"
          aria-expanded={!!anchor}
          onClick={(e) => setAnchor(e.currentTarget)}
          disabled={disabled}
        >
          <MoreVertRounded fontSize="small" />
        </IconButton>
        <Menu anchorEl={anchor} open={!!anchor} onClose={() => setAnchor(null)}>
          <MenuItem
            disabled={disabled || !!error}
            onClick={() => {
              setAnchor(null);
              onRotate();
            }}
          >
            {tr("重置地址")}
          </MenuItem>
          <MenuItem
            disabled={disabled}
            sx={{ color: "error.main" }}
            onClick={() => {
              setAnchor(null);
              onRemove();
            }}
          >
            {tr("移除回调")}
          </MenuItem>
        </Menu>
      </Stack>
      {error && <Alert severity="warning">{error}</Alert>}
      {issued ? (
        <Box
          sx={{
            display: "grid",
            gridTemplateColumns: {
              xs: "minmax(0,1fr)",
              md: rule ? "minmax(0,1.3fr) minmax(0,1fr)" : "minmax(0,1fr)",
            },
            gap: 1.5,
            alignItems: "stretch",
          }}
        >
          <CallbackValues issued={issued} locked={!ready || !!error} />
          {rule && (
            <Stack
              direction="row"
              alignItems="center"
              gap={1}
              sx={{
                pl: { md: 1.5 },
                borderLeft: { md: "1px solid" },
                borderColor: { md: "divider" },
                minWidth: 0,
              }}
            >
              <Typography variant="body2" color="text.secondary">
                {tr("通知规则 ID")}
              </Typography>
              <Box
                component="code"
                sx={{
                  fontSize: 12,
                  overflowWrap: "anywhere",
                  minWidth: 0,
                  userSelect: "all",
                }}
              >
                {rule}
              </Box>
              <Tooltip title={tr("复制通知规则 ID")}>
                <IconButton
                  size="small"
                  aria-label={tr("复制通知规则 ID")}
                  onClick={() =>
                    void copyText(rule).then(
                      () => notify(tr("已复制。")),
                      () =>
                        notify(tr("复制失败，请选择文本后手动复制。"), "error"),
                    )
                  }
                >
                  <ContentCopyRounded sx={{ fontSize: 16 }} />
                </IconButton>
              </Tooltip>
            </Stack>
          )}
        </Box>
      ) : (
        !error && (
          <Typography variant="body2" color="text.secondary">
            {tr("已生成。未保存地址或密钥时，请重置。")}
          </Typography>
        )
      )}
    </Stack>
  );
}
