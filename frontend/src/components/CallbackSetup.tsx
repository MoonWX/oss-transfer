import { useState } from "react";
import {
  Box,
  Button,
  Chip,
  IconButton,
  MenuItem,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  ContentCopyRounded,
  VisibilityOutlined,
  VisibilityOffOutlined,
} from "@mui/icons-material";
import { t as tr } from "../lib/i18n";
import { useNotify } from "../lib/api";
import { copyText } from "../lib/clipboard";
import {
  callbackHeader,
  callbackSources,
  callbackStatus,
  validRule,
  type CallbackBinding,
  type Provider,
  type IssuedCallback,
} from "../lib/callback";
import SelectField from "./SelectField";

export function ProviderField({
  label,
  placeholder,
  value,
  onChange,
  optional,
  disabled,
  readOnly,
}: {
  label?: string;
  placeholder?: string;
  value: Provider | "";
  onChange: (provider: Provider | "") => void;
  optional?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
}) {
  const providers = callbackSources();
  return (
    <SelectField
      fullWidth
      size="small"
      label={label ?? tr("事件来源")}
      value={value}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value as Provider | "")}
      slotProps={{
        inputLabel: { shrink: true },
        select: { displayEmpty: true, readOnly },
      }}
      sx={{ minWidth: 0 }}
    >
      {placeholder && <MenuItem value="">{placeholder}</MenuItem>}
      {optional && <MenuItem value="">{tr("稍后接入")}</MenuItem>}
      {Object.entries(providers).map(([id, p]) => (
        <MenuItem key={id} value={id}>
          {p.label}
        </MenuItem>
      ))}
    </SelectField>
  );
}

export function RuleField({
  rule,
  onChange,
  optional,
  disabled,
  readOnly,
}: {
  rule: string;
  onChange: (v: string) => void;
  optional?: boolean;
  disabled?: boolean;
  readOnly?: boolean;
}) {
  const [touched, setTouched] = useState(false);
  const invalid = rule ? !validRule.test(rule) : !optional && touched;
  return (
    <TextField
      size="small"
      fullWidth
      sx={{ minWidth: 0 }}
      label={tr("通知规则 ID")}
      required={!optional}
      onBlur={() => setTouched(true)}
      value={rule}
      slotProps={{ inputLabel: { shrink: true }, input: { readOnly } }}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value)}
      placeholder={optional ? tr("自动生成") : undefined}
      error={invalid}
      helperText={
        invalid
          ? tr("限 1 至 128 位，以字母或数字开头，可含点、短横线和下划线。")
          : undefined
      }
    />
  );
}

export function CallbackStatus({
  binding,
  provider,
}: {
  binding?: CallbackBinding;
  provider: Provider;
}) {
  return (
    <Chip
      label={callbackStatus(binding, provider)}
      size="small"
      variant="outlined"
      color={binding?.accepted ? "success" : "default"}
    />
  );
}

export function CallbackGuide({
  direct,
  provider,
  bucket,
  prefix,
  rule,
}: {
  provider: Provider;
  bucket: string;
  prefix?: string;
  direct?: boolean;
  rule?: string;
}) {
  const p = callbackSources()[provider];
  return (
    <Stack spacing={1} sx={{ minWidth: 0, overflowWrap: "anywhere" }}>
      <Typography variant="body2">
        {direct
          ? tr("从专用队列读取{provider}原始事件，只允许可信来源写入。", {
              provider: p.label,
            })
          : p.hint}
      </Typography>
      <Box>
        {[
          [tr("源存储桶"), bucket],
          [tr("通知规则 ID"), rule],
          [tr("前缀"), prefix],
          [provider === "webhook" ? tr("请求体") : tr("事件类型"), p.event],
          [
            tr("请求头"),
            !direct && p.auth === "header"
              ? provider === "minio" || provider === "seaweedfs"
                ? "Authorization: Bearer " + tr("密钥")
                : callbackHeader + ": " + tr("密钥")
              : undefined,
          ],
        ].map(([name, value]) =>
          value ? (
            <Box
              key={name}
              sx={{
                display: "grid",
                gridTemplateColumns: "minmax(84px, 28%) minmax(0,1fr)",
                gap: 1,
                py: 0.4,
              }}
            >
              <Typography variant="body2" color="text.secondary">
                {name}
              </Typography>
              <Typography
                variant="body2"
                component="code"
                sx={{ whiteSpace: "pre-wrap" }}
              >
                {value}
              </Typography>
            </Box>
          ) : null,
        )}
      </Box>
    </Stack>
  );
}

function CopyValue({
  value,
  mask,
  button,
  locked,
}: {
  locked?: boolean;
  value: string;
  mask: string;
  button: string;
}) {
  const [visible, setVisible] = useState(false);
  const notify = useNotify();
  const label = visible && !locked ? tr("隐藏") : tr("显示完整内容");
  return (
    <Stack
      direction="row"
      gap={0.5}
      sx={{
        borderRadius: "14px",
        p: 1,
        pl: 1.5,
        bgcolor: "action.hover",
        alignItems: "center",
        minWidth: 0,
      }}
    >
      <Typography
        component="code"
        sx={{
          flex: 1,
          minWidth: 0,
          fontFamily: "monospace",
          fontSize: 13,
          overflowWrap: "anywhere",
          userSelect: (!locked && visible) || mask === value ? "all" : "none",
          ...(!visible && mask !== value
            ? {
                display: "-webkit-box",
                WebkitLineClamp: 2,
                WebkitBoxOrient: "vertical",
                overflow: "hidden",
              }
            : {}),
        }}
      >
        {visible && !locked ? value : mask}
      </Typography>
      {mask !== value && (
        <Tooltip title={label}>
          <span>
            <IconButton
              size="small"
              aria-label={label}
              disabled={locked}
              type="button"
              onClick={() => setVisible(!visible)}
            >
              {visible && !locked ? (
                <VisibilityOffOutlined fontSize="small" />
              ) : (
                <VisibilityOutlined fontSize="small" />
              )}
            </IconButton>
          </span>
        </Tooltip>
      )}
      <Button
        size="small"
        type="button"
        disabled={locked}
        startIcon={<ContentCopyRounded />}
        sx={{ flexShrink: 0, whiteSpace: "nowrap" }}
        onClick={() =>
          void copyText(value).then(
            () => notify(tr("已复制。")),
            () => {
              setVisible(true);
              notify(tr("复制失败，请选择文本后手动复制。"), "error");
            },
          )
        }
      >
        {button}
      </Button>
    </Stack>
  );
}

export function CallbackValues({
  issued,
  locked,
}: {
  issued: IssuedCallback;
  locked?: boolean;
}) {
  return (
    <Stack spacing={1} sx={{ minWidth: 0 }}>
      <CopyValue
        value={issued.url}
        locked={locked}
        mask={
          issued.secret
            ? issued.url
            : issued.url
                .slice(0, -43)
                .replace(/(\/r[0-9a-f]{8})[0-9a-f]{24}\/$/, "$1…/") + "••••••"
        }
        button={tr("复制地址")}
      />
      {issued.secret && (
        <>
          <Typography variant="caption" color="text.secondary">
            {issued.provider === "minio" || issued.provider === "seaweedfs"
              ? "Authorization: Bearer"
              : callbackHeader}
          </Typography>
          <CopyValue
            value={issued.secret}
            locked={locked}
            mask="••••••••••••"
            button={tr("复制密钥")}
          />
        </>
      )}
    </Stack>
  );
}
