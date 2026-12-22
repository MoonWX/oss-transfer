import { alpha } from "@mui/material/styles";
import { useState, type ReactNode } from "react";
import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  InputAdornment,
  MenuItem,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  AddRounded,
  CableOutlined,
  CheckRounded,
  InfoOutlined,
} from "@mui/icons-material";
import { t as tr } from "../lib/i18n";
import {
  fifoGroup,
  newQueue,
  queueFields,
  queuePath,
  safeQueue,
  type QueueBinding,
  type QueueCatalog,
  type QueueProfile,
} from "../lib/queues";
import { type TransferForm } from "../lib/transferDraft";
import { CallbackGuide, ProviderField, RuleField } from "./CallbackSetup";
import { QueueConnectionDialog, testQueue } from "./QueueConnectionDialog";
import { HelpDetails } from "./Common";
import SelectField from "./SelectField";
import { ReceiverPicker, ReceiverOptions } from "./ReceiverSetup";

type Props = {
  form: TransferForm;
  onChange: (patch: Partial<TransferForm>) => void;
  catalog: QueueCatalog;
  disabled: boolean;
};

function Hint({ label, hint }: { label: string; hint: string }) {
  return (
    <Tooltip arrow title={hint} describeChild enterTouchDelay={0}>
      <Box
        component="span"
        role="img"
        aria-label={label}
        tabIndex={0}
        sx={{ display: "flex", color: "text.secondary" }}
      >
        <InfoOutlined sx={{ fontSize: 17 }} />
      </Box>
    </Tooltip>
  );
}

function Columns({
  template,
  connection,
  children,
}: {
  template: string;
  connection?: boolean;
  children: ReactNode;
}) {
  return (
    <Box
      sx={{
        display: "grid",
        minWidth: 0,
        gap: 1.5,
        alignItems: "start",
        gridTemplateColumns: "minmax(0,1fr)",
        "@container transfer (520px <= width < 780px)": {
          gridTemplateColumns: connection
            ? "minmax(196px,1fr) minmax(0,1.58fr)"
            : "repeat(2,minmax(0,1fr))",
          "& > :last-child:nth-child(odd)": { gridColumn: "1 / -1" },
        },
        "@container transfer (min-width: 780px)": {
          gridTemplateColumns: template,
        },
        "& > *": { minWidth: 0 },
        "& > .MuiButton-root": { whiteSpace: "nowrap" },
      }}
    >
      {children}
    </Box>
  );
}

function QueueSwitch({
  active,
  disabled,
  onSelect,
}: {
  active: boolean;
  disabled: boolean;
  onSelect: (v: boolean) => void;
}) {
  return (
    <Box
      role="group"
      aria-label={tr("消息队列")}
      sx={{
        display: "grid",
        gridTemplateColumns: "1fr 1fr",
        containerType: "inline-size",
        gap: 0.25,
        borderRadius: "16px",
        p: 0.5,
        bgcolor: (theme) => alpha(theme.palette.primary.main, 0.055),
      }}
    >
      {[tr("内置队列"), tr("外部队列")].map((label, i) => {
        const selected = active === (i === 1);
        return (
          <Button
            key={i}
            aria-pressed={selected}
            type="button"
            disabled={disabled}
            size="small"
            color={selected ? "primary" : "inherit"}
            startIcon={selected ? <CheckRounded /> : undefined}
            onClick={() => !selected && onSelect(i === 1)}
            sx={{
              borderRadius: "12px",
              px: 0.75,
              whiteSpace: "nowrap",
              minWidth: 0,
              minHeight: 36,
              fontSize: "clamp(12px, 6.4cqi, 14px)",
              fontWeight: selected ? 650 : 450,
              bgcolor: (theme) =>
                selected
                  ? alpha(
                      theme.palette.primary.main,
                      theme.palette.mode === "dark" ? 0.22 : 0.13,
                    )
                  : "transparent",
              "&:hover": {
                bgcolor: (theme) =>
                  alpha(theme.palette.primary.main, selected ? 0.18 : 0.07),
              },
              "& .MuiButton-startIcon": { ml: 0, mr: 0.5 },
              "@container (max-width: 210px)": {
                px: 0.25,
                "& .MuiButton-startIcon": { mr: 0.25 },
                "& .MuiButton-startIcon svg": { fontSize: 16 },
              },
            }}
          >
            {label}
          </Button>
        );
      })}
    </Box>
  );
}

function ConnectionLabel({ profile }: { profile: QueueProfile }) {
  const driver = queueFields(profile.type).name;
  const hasDriver = profile.name.toLowerCase().includes(driver.toLowerCase());
  return (
    <Box
      component="span"
      title={hasDriver ? profile.name : profile.name + " · " + driver}
      sx={{ display: "flex", minWidth: 0, alignItems: "baseline", gap: 1 }}
    >
      <Box
        component="span"
        sx={{ overflow: "hidden", textOverflow: "ellipsis" }}
      >
        {profile.name}
      </Box>
      {!hasDriver && (
        <Typography
          component="span"
          noWrap
          variant="caption"
          color="text.secondary"
        >
          {driver}
        </Typography>
      )}
    </Box>
  );
}
type BoundProps = {
  profile: QueueProfile;
  q: QueueBinding;
  disabled: boolean;
  change: (patch: Partial<QueueBinding>) => void;
};

function GroupField({ profile, q, change, disabled }: BoundProps) {
  const fields = queueFields(profile.type);
  if (!fields.group) return null;
  return (
    <TextField
      fullWidth
      size="small"
      label={fields.group}
      value={q.group ?? ""}
      disabled={disabled}
      required={fields.requiredGroup}
      onChange={(e) => change({ group: e.target.value })}
      placeholder={fields.requiredGroup ? undefined : tr("自动生成")}
      slotProps={{
        inputLabel: { shrink: true },
        input: {
          endAdornment: (
            <InputAdornment position="end">
              <Hint
                label={fields.group}
                hint={tr(
                  "每个任务使用独立消费组。多个任务共用一个组可能漏收事件。",
                )}
              />
            </InputAdornment>
          ),
        },
      }}
    />
  );
}

function Options(props: BoundProps) {
  const { profile, q, disabled, change } = props;
  const [pending, setPending] = useState(false);
  const [result, setResult] = useState<{
    severity: "error" | "warning" | "success";
    message: string;
  }>();
  const { type } = profile;
  const fields = queueFields(type);
  async function test() {
    setPending(true);
    setResult(undefined);
    try {
      const { success, message } = await testQueue(
        queuePath + "/" + profile.id,
        {},
      );
      setResult({ severity: success ? "success" : "warning", message });
    } catch (e) {
      setResult({
        severity: "error",
        message: e instanceof Error ? e.message : tr("连接失败"),
      });
    } finally {
      setPending(false);
    }
  }
  const quarantine =
    fields.channel === tr("主题")
      ? tr("异常消息隔离主题")
      : type === "jetstream"
        ? tr("隔离 Subject")
        : tr("异常消息隔离队列");
  return (
    <Stack spacing={1.5} sx={{ pt: 1 }}>
      <Columns template="repeat(2,minmax(0,1fr))">
        {q.mode === "callback" && <GroupField {...props} />}
        {type === "redis" && (
          <>
            <TextField
              label={tr("消费者名称")}
              value={q.consumer ?? ""}
              onChange={(e) => change({ consumer: e.target.value })}
              placeholder={tr("自动生成")}
              slotProps={{ inputLabel: { shrink: true } }}
              size="small"
              disabled={disabled}
            />
            <TextField
              label={tr("消息字段")}
              value={q.field ?? ""}
              onChange={(e) => change({ field: e.target.value })}
              placeholder="body"
              slotProps={{ inputLabel: { shrink: true } }}
              size="small"
              disabled={disabled}
            />
          </>
        )}
        {type === "jetstream" && (
          <TextField
            required
            label="Subject"
            value={q.subject ?? ""}
            onChange={(e) => change({ subject: e.target.value })}
            size="small"
            disabled={disabled}
          />
        )}
        {type === "rabbitmq" && (
          <SelectField
            label={tr("队列类型")}
            value={q.queueType ?? "quorum"}
            onChange={(e) =>
              change({ queueType: e.target.value as QueueBinding["queueType"] })
            }
            size="small"
            disabled={disabled}
          >
            <MenuItem value="quorum">quorum</MenuItem>
            <MenuItem value="classic">classic</MenuItem>
          </SelectField>
        )}
        {type === "sqs" && fifoGroup(q) && (
          <TextField
            required
            label={tr("消息组 ID")}
            value={q.messageGroup ?? ""}
            onChange={(e) => change({ messageGroup: e.target.value })}
            size="small"
            disabled={disabled}
          />
        )}
        <TextField
          size="small"
          disabled={disabled}
          label={quarantine}
          value={q.quarantine ?? ""}
          placeholder={tr("不启用")}
          error={
            !!q.quarantine &&
            (q.quarantine.trim().toLowerCase() ===
              q.channel.trim().toLowerCase() ||
              (type === "jetstream" && q.quarantine === q.subject))
          }
          onChange={(e) => change({ quarantine: e.target.value })}
          slotProps={{
            inputLabel: { shrink: true },
            input: {
              endAdornment: (
                <InputAdornment position="end">
                  <Hint
                    label={quarantine}
                    hint={tr(
                      "格式错误的消息可单独隔离。请使用独立队列，限制访问权限。",
                    )}
                  />
                </InputAdornment>
              ),
            },
          }}
        />
      </Columns>
      <Stack direction="row" alignItems="center" gap={1} flexWrap="wrap">
        <Typography
          color="text.secondary"
          variant="body2"
          sx={{ flex: 1, overflowWrap: "anywhere" }}
        >
          {fields.name}　{profile.address}
        </Typography>
        <Button
          type="button"
          size="small"
          disabled={disabled}
          loading={pending}
          startIcon={<CableOutlined />}
          onClick={() => void test()}
        >
          {tr("测试连接")}
        </Button>
      </Stack>
      {result && <Alert severity={result.severity}>{result.message}</Alert>}
    </Stack>
  );
}

export function QueueSetup({
  form,
  onChange,
  catalog,
  disabled,
  children,
  receiverAction,
}: Props & { children: ReactNode; receiverAction?: ReactNode }) {
  const { queue: q, callbackDraftId: id } = form;
  const { profile, profiles, error, loading, available, refresh } = catalog;
  const [adding, setAdding] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const fields = profile && queueFields(profile.type);
  const direct = q?.mode === "direct";
  const change = (patch: Partial<QueueBinding>) => {
    if (q) onChange({ queue: { ...q, ...patch } });
  };
  function select(next?: QueueProfile) {
    const queue = newQueue(next);
    if (direct) {
      queue.mode = "direct";
      queue.format = q.format;
      queue.ruleId = q.ruleId;
    }
    onChange({ queue });
  }
  const toggle = (
    <QueueSwitch
      active={!!q}
      disabled={disabled}
      onSelect={(v) => onChange({ queue: v ? newQueue() : undefined })}
    />
  );
  const cols = "minmax(0,1fr) ";
  const callbackCols =
    cols + (form.callbackProvider === "jdcloud" ? cols : "") + "auto";
  if (!q)
    return (
      <Columns template={"minmax(186px,1.12fr) " + callbackCols}>
        {toggle}
        {children}
      </Columns>
    );
  const method = (
    <Box sx={{ position: "relative", minWidth: 0 }}>
      <SelectField
        label={tr("接入方式")}
        value={q.mode}
        size="small"
        disabled={disabled}
        fullWidth
        sx={
          q.mode === "receiver"
            ? undefined
            : { "& .MuiSelect-select": { pr: "60px !important" } }
        }
        onChange={(e) => {
          const mode = e.target.value as QueueBinding["mode"];
          if (mode === q.mode) return;
          if (mode === "receiver" || q.mode === "receiver")
            onChange({
              queue: { ...newQueue(), mode },
              callbackProvider:
                mode === "receiver"
                  ? (q.format ?? form.callbackProvider)
                  : undefined,
              callbackRuleId: undefined,
            });
          else if (mode === "direct" && id) setConfirm(true);
          else change({ mode });
        }}
      >
        <MenuItem value="callback">{tr("源桶回调")}</MenuItem>
        <MenuItem value="receiver">{tr("独立接收器")}</MenuItem>
        <MenuItem value="direct">{tr("队列直读")}</MenuItem>
      </SelectField>
      {q.mode !== "receiver" && (
        <Box
          sx={{
            position: "absolute",
            top: "50%",
            transform: "translateY(-50%)",
            right: 34,
          }}
        >
          <Hint
            label={tr("接入方式")}
            hint={tr(
              "源桶回调由 Master 接收。独立接收器可在 Master 离线时接收。已有队列通知时选队列直读。",
            )}
          />
        </Box>
      )}
    </Box>
  );
  if (q.mode === "receiver")
    return (
      <>
        <Columns template="minmax(186px,1.15fr) minmax(0,1fr) minmax(0,1fr)">
          {toggle}
          {method}
          <ProviderField
            placeholder={tr("全部来源")}
            value={form.callbackProvider ?? ""}
            disabled={disabled}
            onChange={(provider) =>
              onChange({
                queue: { ...newQueue(), mode: "receiver" },
                callbackProvider: provider || undefined,
                callbackRuleId: undefined,
              })
            }
          />
        </Columns>
        <ReceiverPicker
          form={form}
          catalog={catalog}
          onChange={onChange}
          disabled={disabled}
          action={receiverAction}
        />
      </>
    );
  const directCount =
    2 + (q.format === "jdcloud" ? 1 : 0) + (fields?.group ? 1 : 0);
  const bound = profile && { profile, q, change, disabled };
  return (
    <>
      <Columns
        connection={!!profile}
        template={
          profile
            ? "minmax(186px,1fr) minmax(0,1.5fr) minmax(0,1fr)"
            : "minmax(186px,1fr) minmax(0,1fr) minmax(0,1.5fr)"
        }
      >
        {toggle}
        {!profile && method}
        <Stack
          direction="row"
          alignItems="center"
          gap={1}
          sx={{ containerType: "inline-size" }}
        >
          <SelectField
            fullWidth
            label={tr("队列连接")}
            value={profile?.id ?? ""}
            size="small"
            sx={{ minWidth: 0 }}
            disabled={disabled || loading || !available}
            onChange={(e) =>
              select(profiles.find((p) => p.id === e.target.value))
            }
            slotProps={{
              inputLabel: { shrink: true },
              select: { displayEmpty: true },
            }}
          >
            <MenuItem value="" disabled>
              {loading
                ? tr("加载中")
                : profiles.length
                  ? tr("选择队列连接")
                  : tr("暂无可用连接")}
            </MenuItem>
            {profiles.map((p) => (
              <MenuItem key={p.id} value={p.id}>
                <ConnectionLabel profile={p} />
              </MenuItem>
            ))}
          </SelectField>
          <Button
            type="button"
            startIcon={<AddRounded />}
            disabled={disabled || !available || !!error}
            onClick={() => setAdding(true)}
            sx={{
              whiteSpace: "nowrap",
              flexShrink: 0,
              px: 0.5,
              "@container (max-width: 312px)": {
                fontSize: 12,
                px: 0.25,
                "& .MuiButton-startIcon": { mr: 0.25 },
              },
            }}
          >
            {tr("新建连接")}
          </Button>
        </Stack>
        {fields && (
          <TextField
            fullWidth
            label={fields.channel}
            size="small"
            value={q.channel}
            onChange={(e) => change({ channel: e.target.value })}
            disabled={disabled}
            placeholder={fields.example}
            slotProps={{
              inputLabel: { shrink: true },
              htmlInput: { autoComplete: "off", spellCheck: false },
            }}
          />
        )}
      </Columns>
      {!loading && (error || !available || (!profile && q.connectionId)) && (
        <Alert
          severity="warning"
          action={
            <Button type="button" onClick={() => void refresh()}>
              {tr("重试")}
            </Button>
          }
        >
          {error ||
            (!available
              ? tr("Master 未安装队列组件。")
              : tr("队列连接已失效，请重新选择。"))}
        </Alert>
      )}
      {!safeQueue(q) && (
        <Alert severity="warning">
          {tr("队列名称和地址不能包含凭据或查询参数。")}
        </Alert>
      )}
      {bound && (
        <Columns
          template={
            direct
              ? "repeat(" + directCount + ",minmax(0,1fr))"
              : cols + callbackCols
          }
        >
          {method}
          {direct ? (
            <>
              <ProviderField
                label={tr("消息格式")}
                value={q.format ?? ""}
                onChange={(p) =>
                  change({ format: p || undefined, ruleId: undefined })
                }
                disabled={disabled}
              />
              {q.format === "jdcloud" && (
                <RuleField
                  rule={q.ruleId ?? ""}
                  onChange={(ruleId) => change({ ruleId })}
                  disabled={disabled}
                />
              )}
              <GroupField {...bound} />
            </>
          ) : (
            children
          )}
        </Columns>
      )}
      {adding && (
        <QueueConnectionDialog
          onCancel={() => setAdding(false)}
          onSaved={(saved) => {
            setAdding(false);
            select(saved);
            void refresh();
          }}
        />
      )}
      <Dialog
        open={confirm}
        onClose={() => setConfirm(false)}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle>{tr("更改事件接入方式？")}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" sx={{ mb: 1.5 }}>
            {tr("已收到的事件会保留。")}
          </Typography>
          <Alert severity="warning">
            {tr("创建任务后，旧回调地址将失效。请更新源桶通知。")}
          </Alert>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirm(false)}>{tr("取消")}</Button>
          <Button
            variant="contained"
            disabled={disabled}
            onClick={() => {
              setConfirm(false);
              change({ mode: "direct" });
            }}
          >
            {tr("继续")}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

export function QueueDetails({ form, catalog, disabled, onChange }: Props) {
  const { queue: q } = form;
  const profile = catalog.profile;
  const direct = q?.mode === "direct";
  const provider = direct ? q.format : form.callbackProvider;
  const rule = direct ? q.ruleId : form.callbackRuleId;
  const fields = profile && queueFields(profile.type);
  const required =
    !!q &&
    !!profile &&
    ((!direct && fields?.requiredGroup) ||
      profile.type === "jetstream" ||
      (profile.type === "sqs" && fifoGroup(q)));
  const [show, setShow] = useState<boolean>();
  const visible = !!(show ?? required);
  const help = provider && (
    <HelpDetails summary={direct ? tr("消息格式说明") : tr("源桶通知设置")}>
      <Box sx={{ pt: 1 }}>
        <CallbackGuide
          provider={provider}
          direct={direct}
          rule={rule}
          bucket={form.sourceBucket.trim()}
          prefix={form.sourceMode === "all" ? "" : form.sourceSelection}
        />
      </Box>
    </HelpDetails>
  );
  if (q?.mode === "receiver")
    return catalog.bound && profile ? (
      <Box
        sx={{
          display: "flex",
          gap: 2,
          flexWrap: "wrap",
          alignItems: "start",
          minWidth: 0,
        }}
      >
        <HelpDetails summary={tr("队列详情")}>
          <ReceiverOptions queue={q} profile={profile} />
        </HelpDetails>
        {help}
      </Box>
    ) : null;
  if (!q || !profile) return direct ? null : help;
  return (
    <Box
      sx={{
        display: "flex",
        gap: 2,
        flexWrap: "wrap",
        alignItems: "start",
        minWidth: 0,
      }}
    >
      <Box sx={{ width: visible ? "100%" : "auto" }}>
        <Box
          component="button"
          type="button"
          aria-expanded={visible}
          onClick={() => setShow(!visible)}
          sx={{
            display: "inline-flex",
            cursor: "pointer",
            bgcolor: "transparent",
            border: 0,
            px: 0,
            py: 0.5,
            color: "primary.main",
            typography: "body2",
            alignItems: "center",
            "&:hover": { textDecoration: "underline" },
          }}
        >
          <Box
            component="span"
            sx={{
              display: "list-item",
              listStylePosition: "inside",
              listStyleType: visible ? "disclosure-open" : "disclosure-closed",
            }}
          >
            {tr("队列选项")}
          </Box>
        </Box>
        {visible && (
          <Options
            profile={profile}
            q={q}
            disabled={disabled}
            change={(patch) => onChange({ queue: { ...q, ...patch } })}
          />
        )}
      </Box>
      {help}
    </Box>
  );
}
