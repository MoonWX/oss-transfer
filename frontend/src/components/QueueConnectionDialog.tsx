import { useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  IconButton,
  InputAdornment,
  ListSubheader,
  MenuItem,
  Stack,
  TextField,
  Typography,
} from "@mui/material";
import {
  CableOutlined,
  CheckRounded,
  CloseRounded,
  LockOutlined,
} from "@mui/icons-material";
import { api } from "../lib/api";
import { t as tr } from "../lib/i18n";
import {
  drivers,
  queueFields,
  queuePath,
  type Driver,
  type QueueProfile,
} from "../lib/queues";
import { HelpDetails } from "./Common";
import SelectField from "./SelectField";

type Credentials = {
  type: Driver;
  name: string;
  address?: string;
  auth?: string;
  username?: string;
  password?: string;
  token?: string;
  accessKey?: string;
  secretKey?: string;
  connectionString?: string;
  namespace?: string;
  sessionTimeoutSeconds?: string;
  plaintext?: boolean;
};
type Probe = { transportOnly: boolean };
type Notice = { success: boolean; message: string };

function localBrokers(address?: string) {
  return address
    ?.split(",")
    .every((b) => /^(?:127(?:\.\d{1,3}){3}|\[::1\]):\d+$/.test(b.trim()));
}
function initial(type: Driver, name = ""): Credentials {
  return { type, name, auth: type === "kafka" ? "scram-sha-512" : undefined };
}

export async function testQueue(
  path: string,
  body: unknown,
  signal?: AbortSignal,
): Promise<Notice> {
  const reply = await api<Probe>(path + "/test", {
    method: "POST",
    body,
    timeoutMs: 25000,
    signal,
  });
  return {
    success: !reply.transportOnly,
    message: reply.transportOnly
      ? tr("地址可达，未验证凭据和队列权限。")
      : tr("连接成功"),
  };
}

// Credentials live only in this dialog. Switching driver or closing unmounts
// secret inputs and discards all fields except the display name.
export function QueueConnectionDialog({
  onCancel,
  onSaved,
}: {
  onCancel: () => void;
  onSaved: (profile: QueueProfile) => void;
}) {
  const [draft, setDraft] = useState<Credentials>(() => initial("kafka"));
  const [working, setWorking] = useState<"save" | "test">();
  const [notice, setNotice] = useState<Notice>();
  const [error, setError] = useState("");
  const locked = useRef(false);
  const { type } = draft;
  const fields = queueFields(type);
  const kafka = type === "kafka";
  const keys = type === "rocketmq" || type === "smq";
  const login =
    type === "rabbitmq" ||
    type === "amqp10" ||
    type === "redis" ||
    (kafka && !!draft.auth);
  const tls =
    !["pubsub", "sqs", "servicebus"].includes(type) &&
    !draft.plaintext &&
    !/^(?:redis|amqp|pulsar|nats):\/\//.test(draft.address ?? "");
  const pending = !!working;
  const change = (next: Credentials) => {
    if (locked.current) return;
    setNotice(undefined);
    setError("");
    if (next.plaintext && !localBrokers(next.address))
      next = { ...next, plaintext: undefined };
    setDraft(next);
  };
  async function request(action: "save" | "test") {
    if (locked.current) return;
    setError("");
    setNotice(undefined);
    if (action === "save" && !draft.name.trim()) {
      setError(tr("请填写连接名称。"));
      return;
    }
    const body = {
      ...draft,
      name: draft.name.trim(),
      address: draft.address?.trim(),
      username: draft.username?.trim(),
      accessKey: draft.accessKey?.trim(),
      namespace: draft.namespace?.trim(),
      sessionTimeoutSeconds: draft.sessionTimeoutSeconds
        ? Number(draft.sessionTimeoutSeconds)
        : undefined,
    };
    if (
      (fields.address && !body.address) ||
      (type === "servicebus" && !body.connectionString) ||
      (login && type !== "redis" && (!body.username || !body.password)) ||
      (type === "smq" && (!body.accessKey || !body.secretKey)) ||
      (keys && !!body.accessKey !== !!body.secretKey) ||
      (body.sessionTimeoutSeconds !== undefined &&
        (!Number.isInteger(body.sessionTimeoutSeconds) ||
          body.sessionTimeoutSeconds < 9 ||
          body.sessionTimeoutSeconds > 300))
    ) {
      setError(tr("请检查地址和认证信息。"));
      return;
    }
    locked.current = true;
    setWorking(action);
    try {
      if (action === "test") setNotice(await testQueue(queuePath, body));
      else {
        const res = await api<{ data: QueueProfile }>(queuePath, {
          method: "POST",
          body,
        });
        onSaved(res.data);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : tr("连接失败"));
    } finally {
      locked.current = false;
      setWorking(undefined);
    }
  }
  function input(
    key: Exclude<keyof Credentials, "type" | "auth" | "plaintext">,
    label: string,
    options: { secret?: boolean; wide?: boolean; placeholder?: string } = {},
  ) {
    const lock = options.secret || (key === "address" && tls);
    return (
      <TextField
        key={key}
        size="small"
        fullWidth
        disabled={pending}
        sx={{ gridColumn: options.wide ? "1/-1" : undefined, minWidth: 0 }}
        label={label}
        value={draft[key] ?? ""}
        placeholder={options.placeholder}
        type={
          options.secret
            ? "password"
            : key === "sessionTimeoutSeconds"
              ? "number"
              : "text"
        }
        autoComplete={options.secret ? "new-password" : "off"}
        onChange={(e) => change({ ...draft, [key]: e.target.value })}
        slotProps={{
          inputLabel: { shrink: true },
          htmlInput: {
            spellCheck: false,
            autoCapitalize: "none",
            ...(key === "sessionTimeoutSeconds" ? { min: 9, max: 300 } : {}),
          },
          input: {
            endAdornment: lock ? (
              <InputAdornment position="end">
                <LockOutlined sx={{ fontSize: 16 }} />
                {!options.secret && (
                  <Typography variant="caption" sx={{ ml: 0.5 }}>
                    TLS
                  </Typography>
                )}
              </InputAdornment>
            ) : undefined,
          },
        }}
      />
    );
  }
  function option(t: Driver) {
    return (
      <MenuItem key={t} value={t}>
        {queueFields(t).name}
      </MenuItem>
    );
  }
  return (
    <Dialog
      open
      onClose={() => !locked.current && onCancel()}
      maxWidth="sm"
      fullWidth
      aria-labelledby="queue-dialog-title"
      slotProps={{
        paper: {
          sx: {
            m: { xs: 1.5, sm: 4 },
            width: { xs: "calc(100% - 24px)", sm: "100%" },
          },
        },
      }}
    >
      <DialogTitle
        id="queue-dialog-title"
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 1,
        }}
      >
        {tr("新建队列连接")}
        <IconButton
          size="small"
          aria-label={tr("关闭")}
          disabled={pending}
          onClick={onCancel}
        >
          <CloseRounded />
        </IconButton>
      </DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }} key={type}>
          <Box
            sx={{
              display: "grid",
              gap: 2,
              gridTemplateColumns: {
                xs: "minmax(0,1fr)",
                sm: "repeat(2,minmax(0,1fr))",
              },
            }}
          >
            <SelectField
              label={tr("队列类型")}
              value={type}
              disabled={pending}
              fullWidth
              size="small"
              onChange={(e) =>
                change(initial(e.target.value as Driver, draft.name))
              }
            >
              <ListSubheader>{tr("通用队列")}</ListSubheader>
              {drivers.slice(0, 7).map(option)}
              <ListSubheader>{tr("云消息服务")}</ListSubheader>
              {drivers.slice(7).map(option)}
            </SelectField>
            {input("name", tr("连接名称"))}
            {fields.address &&
              input("address", fields.address, {
                wide: true,
                placeholder: fields.addressHint,
              })}
            {kafka && (
              <SelectField
                label={tr("认证方式")}
                disabled={pending}
                size="small"
                value={draft.auth || "tls"}
                sx={{ gridColumn: "1/-1" }}
                onChange={(e) =>
                  change({
                    ...draft,
                    auth: e.target.value === "tls" ? "" : e.target.value,
                    username: undefined,
                    password: undefined,
                  })
                }
              >
                <MenuItem value="scram-sha-512">SCRAM-SHA-512</MenuItem>
                <MenuItem value="scram-sha-256">SCRAM-SHA-256</MenuItem>
                <MenuItem value="tls">
                  {draft.plaintext ? tr("无认证") : tr("仅 TLS")}
                </MenuItem>
              </SelectField>
            )}
            {login &&
              input("username", tr("用户名"), {
                placeholder: type === "redis" ? tr("选填") : undefined,
              })}
            {login &&
              input("password", tr("密码"), {
                secret: true,
                placeholder: type === "redis" ? tr("选填") : undefined,
              })}
            {keys &&
              input("accessKey", "AccessKey ID", {
                placeholder: type === "rocketmq" ? tr("选填") : undefined,
              })}
            {keys &&
              input("secretKey", "AccessKey Secret", {
                secret: true,
                placeholder: type === "rocketmq" ? tr("选填") : undefined,
              })}
            {(type === "pulsar" || type === "jetstream") &&
              input("token", tr("访问令牌"), {
                wide: true,
                secret: true,
                placeholder: tr("选填"),
              })}
            {type === "servicebus" &&
              input("connectionString", tr("连接字符串"), {
                secret: true,
                wide: true,
              })}
            {(type === "sqs" || type === "pubsub") && (
              <TextField
                label={tr("认证方式")}
                size="small"
                sx={{ gridColumn: "1/-1" }}
                slotProps={{ input: { readOnly: true } }}
                value={
                  type === "sqs" ? tr("AWS 默认凭据链") : tr("应用默认凭据")
                }
              />
            )}
          </Box>
          {(kafka || keys) && (
            <HelpDetails summary={tr("高级选项")}>
              <Stack spacing={1.5} sx={{ pt: 1 }}>
                {kafka &&
                  input("sessionTimeoutSeconds", tr("会话超时（秒）"), {
                    placeholder: "9 – 300",
                  })}
                {kafka && localBrokers(draft.address) && (
                  <FormControlLabel
                    control={
                      <Checkbox
                        checked={!!draft.plaintext}
                        disabled={pending}
                        onChange={(e) =>
                          change({ ...draft, plaintext: e.target.checked })
                        }
                      />
                    }
                    label={tr("仅本机调试，允许明文连接")}
                  />
                )}
                {type === "rocketmq" &&
                  input("namespace", tr("命名空间"), {
                    placeholder: tr("选填"),
                  })}
                {keys &&
                  input("token", tr("临时安全令牌（可选）"), { secret: true })}
              </Stack>
            </HelpDetails>
          )}
          {!window.isSecureContext && (
            <Alert severity="warning">
              {tr("当前为 HTTP，建议改用 HTTPS。")}
            </Alert>
          )}
          {error && <Alert severity="error">{error}</Alert>}
          {notice && (
            <Alert severity={notice.success ? "success" : "warning"}>
              {notice.message}
            </Alert>
          )}
        </Stack>
      </DialogContent>
      <DialogActions sx={{ flexWrap: "wrap", rowGap: 1 }}>
        <Button
          type="button"
          loading={working === "test"}
          disabled={pending}
          startIcon={notice?.success ? <CheckRounded /> : <CableOutlined />}
          onClick={() => void request("test")}
        >
          {tr("测试连接")}
        </Button>
        <Box sx={{ flex: 1 }} />
        <Button type="button" disabled={pending} onClick={onCancel}>
          {tr("取消")}
        </Button>
        <Button
          type="button"
          variant="contained"
          loading={working === "save"}
          disabled={pending}
          onClick={() => void request("save")}
        >
          {tr("保存并使用")}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
