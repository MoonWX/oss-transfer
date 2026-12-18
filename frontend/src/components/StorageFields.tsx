import { useId, useMemo, useState } from "react";
import {
  Alert,
  Autocomplete,
  Box,
  MenuItem,
  TextField,
  Typography,
} from "@mui/material";
import { RefreshRounded } from "@mui/icons-material";
import { useApi } from "../lib/api";
import { t as tr, useI18n } from "../lib/i18n";
import SelectField from "./SelectField";

export type Connection = { alias: string; endpoint: string };
type BucketList = {
  buckets?: string[];
  listBucketsDenied?: boolean;
  warning?: string;
};

type Props = {
  side: "源" | "目标";
  configs: Connection[];
  connection?: Connection;
  bucket: string;
  onAlias: (value: string) => void;
  onBucket: (value: string) => void;
};

export function OssFields({
  side,
  configs,
  connection,
  bucket,
  onAlias,
  onBucket,
}: Props) {
  useI18n();
  const alias = connection?.alias ?? "";
  const addressId = useId();
  return (
    <Box
      sx={{
        display: "grid",
        gap: 1.5,
        alignItems: "start",
        gridTemplateColumns: {
          xs: "minmax(0,1fr)",
          sm: "repeat(2,minmax(0,1fr))",
        },
      }}
    >
      <SelectField
        required
        label={tr("{value1}存储连接", { value1: tr(side) })}
        value={alias}
        onChange={(e) => {
          if (e.target.value !== alias) onAlias(e.target.value);
        }}
        slotProps={{
          select: {
            renderValue: () => alias,
            MenuProps: {
              slotProps: {
                paper: { sx: { maxWidth: "min(360px, calc(100vw - 32px))" } },
              },
            },
          },
        }}
        sx={{ minWidth: 0 }}
      >
        {configs.map((config, index) => (
          <MenuItem
            key={config.alias}
            value={config.alias}
            aria-label={config.alias}
            aria-describedby={
              config.endpoint ? addressId + "-" + index : undefined
            }
            sx={{
              display: "block",
              whiteSpace: "normal",
              overflowWrap: "anywhere",
            }}
          >
            <Typography component="div" variant="body2">
              {config.alias}
            </Typography>
            {config.endpoint && (
              <Typography
                id={addressId + "-" + index}
                component="div"
                variant="caption"
                color="text.secondary"
              >
                {config.endpoint}
              </Typography>
            )}
          </MenuItem>
        ))}
      </SelectField>
      {/* A change of endpoint also cancels any pending list request. */}
      <BucketField
        key={JSON.stringify([side, alias, connection?.endpoint])}
        label={tr("{value1}存储桶", { value1: tr(side) })}
        alias={alias}
        value={bucket}
        onChange={onBucket}
      />
    </Box>
  );
}

// A list action is never a bucket name, even if a provider returns a bucket
// with the same name as the translated label. Keep it keyboard accessible.
const refresh = { kind: "refresh" } as const;
const message = { kind: "message" } as const;
type Choice =
  { kind: "bucket"; name: string } | typeof refresh | typeof message;

function BucketField({
  alias,
  label,
  value,
  onChange,
}: {
  alias: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const [requested, setRequested] = useState(false);
  const [open, setOpen] = useState(false);
  const [filtering, setFiltering] = useState(false);
  const {
    data,
    loading,
    error,
    refresh: reload,
  } = useApi<BucketList>(
    requested && alias
      ? "/api/master/s3-config/" + encodeURIComponent(alias) + "/buckets"
      : null,
  );
  const busy = loading || (requested && !data && !error);
  const denied = data?.listBucketsDenied;
  const problem = denied
    ? tr("无权列出存储桶，请输入桶名")
    : error
      ? tr("无法获取列表，请输入桶名")
      : !data?.buckets?.length
        ? tr("未列出存储桶，请输入桶名")
        : "";
  const options = useMemo<Choice[]>(() => {
    if (busy || !requested) return [];
    if (problem) return [message, refresh];
    const query = filtering ? value.trim().toLowerCase() : "";
    const names = data?.buckets ?? [];
    const matches = query
      ? names.filter((name) => name.toLowerCase().includes(query))
      : names;
    // A list item is distinct from the free text, even when the names match.
    // Selecting the current bucket must still trigger onChange to close it.
    return [
      ...matches.map((name) => ({ kind: "bucket" as const, name })),
      refresh,
    ];
  }, [busy, requested, problem, data, filtering, value]);
  // Do not cover the next field while entering a manual bucket name.
  const manual =
    filtering &&
    !!value &&
    (busy ||
      !!problem ||
      options.length === 1 ||
      (options.length === 2 &&
        options[0].kind === "bucket" &&
        options[0].name === value));
  const action = error || denied ? tr("重试") : tr("刷新列表");
  const optionLabel = (option: Choice | string) =>
    typeof option === "string"
      ? option
      : option.kind === "bucket"
        ? option.name
        : option === refresh
          ? action
          : problem;
  const closeList = () => {
    setOpen(false);
    setFiltering(false);
  };
  return (
    <>
      <Autocomplete<Choice, false, true, true>
        sx={{ minWidth: 0 }}
        freeSolo
        disableClearable
        // Manage selection close here so an unrelated form update cannot
        // resync the keyboard highlight to the unfinished input in MUI.
        disableCloseOnSelect
        openOnFocus
        forcePopupIcon={Boolean(alias)}
        open={Boolean(alias) && open && !manual}
        openText={tr("获取存储桶列表")}
        closeText={tr("关闭")}
        loading={busy}
        loadingText={tr("正在获取存储桶列表")}
        onOpen={(event) => {
          if (!alias) return;
          if (event.type !== "change") setFiltering(false);
          setRequested(true);
          setOpen(true);
        }}
        onClose={closeList}
        options={options}
        filterOptions={(choices) => choices}
        getOptionDisabled={(choice) => choice === message}
        getOptionLabel={optionLabel}
        isOptionEqualToValue={(choice, selected: Choice | string) =>
          choice.kind === "bucket" && choice.name === selected
        }
        getOptionKey={(choice) =>
          typeof choice === "string" || choice.kind === "bucket"
            ? "name:" + optionLabel(choice)
            : choice.kind
        }
        value={value}
        inputValue={value}
        onInputChange={(_, next, reason) => {
          if (reason !== "input") return;
          setFiltering(true);
          onChange(next);
        }}
        onChange={(_, choice) => {
          if (choice === refresh) {
            void reload();
          } else if (typeof choice === "string" || choice.kind === "bucket") {
            const next = optionLabel(choice);
            if (next !== value) onChange(next);
            closeList();
          }
        }}
        renderOption={({ key, ...props }, choice) => (
          <Box
            key={key}
            component="li"
            {...props}
            sx={
              choice === refresh
                ? {
                    color: "primary.main",
                    gap: 0.75,
                    borderTop: 1,
                    borderColor: "divider",
                    fontSize: 14,
                  }
                : choice === message
                  ? {
                      "&&&[aria-disabled=true]": { opacity: 1 },
                      fontSize: 13,
                      color: "text.secondary",
                    }
                  : { overflowWrap: "anywhere" }
            }
          >
            {choice === refresh && <RefreshRounded sx={{ fontSize: 17 }} />}
            {optionLabel(choice)}
          </Box>
        )}
        renderInput={(params) => (
          <TextField
            {...params}
            required
            label={label}
            placeholder={tr("输入或选择桶名")}
            inputProps={{
              ...params.inputProps,
              autoCapitalize: "none",
              spellCheck: false,
            }}
          />
        )}
      />
      {!denied && !error && data?.warning && (
        <Alert severity="warning" sx={{ gridColumn: "1 / -1", fontSize: 12 }}>
          {data.warning}
        </Alert>
      )}
    </>
  );
}
