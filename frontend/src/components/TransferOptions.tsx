import type { ComponentProps } from "react";
import { Alert, Box, MenuItem, Tooltip } from "@mui/material";
import { InfoOutlined } from "@mui/icons-material";
import { t as tr, useI18n } from "../lib/i18n";
import {
  conflictPolicies,
  conflictPolicyHelp,
  conflictPolicyLabel,
  type ConflictPolicy,
} from "../lib/conflictPolicy";
import type { TransferForm } from "../lib/transferDraft";
import SelectField from "./SelectField";
import { queueFields, type QueueCatalog } from "../lib/queues";
import { CreateCallback } from "./CreateCallback";

function period(minutes: number) {
  if (minutes === 60) return tr("每小时");
  if (minutes % 60 === 0) return tr("每 {n} 小时", { n: minutes / 60 });
  return tr("每 {n} 分钟", { n: minutes });
}

export function TransferRisk({
  form,
  catalog,
}: {
  form: TransferForm;
  catalog?: QueueCatalog;
}) {
  const risks = [];
  if (form.conflictPolicy === "OVERWRITE_SIZE")
    risks.push(tr("大小相同就跳过，内容改动可能漏传。"));
  if (form.conflictPolicy === "OVERWRITE")
    risks.push(tr("将覆盖目标同名对象或文件。"));
  if (form.mode === "sync") {
    if (form.queue?.mode === "direct") {
      risks.push(tr("源端删除不影响目标。"));
      if (catalog?.profile && !queueFields(catalog.profile.type).group)
        risks.push(tr("与其他任务共用队列可能漏收事件。"));
    } else risks.push(tr("源端删除不影响目标。未接入事件时仅定期补漏。"));
    if (form.queue?.mode !== "receiver" && form.queue?.group?.trim())
      risks.push(tr("与其他任务共用消费组可能漏收事件。"));
  }
  return risks.length ? (
    <Alert severity="warning" sx={{ py: 0.25 }}>
      {risks.join(" ")}
    </Alert>
  ) : null;
}

export function TransferSelect({
  hint,
  hintLabel,
  ...props
}: Pick<
  ComponentProps<typeof SelectField>,
  "label" | "value" | "onChange" | "children"
> & {
  hint: string;
  hintLabel: string;
}) {
  return (
    <Box sx={{ position: "relative", minWidth: 0, alignSelf: "start" }}>
      <SelectField
        {...props}
        fullWidth
        slotProps={{
          select: { SelectDisplayProps: { "aria-description": hint } },
        }}
        sx={{ "& .MuiSelect-select": { pr: "62px !important" } }}
      />
      <Tooltip arrow title={hint} describeChild enterTouchDelay={0}>
        <Box
          tabIndex={0}
          component="span"
          aria-label={hintLabel}
          role="img"
          sx={{
            position: "absolute",
            top: "50%",
            right: 36,
            display: "flex",
            transform: "translateY(-50%)",
            color: "text.secondary",
          }}
        >
          <InfoOutlined sx={{ fontSize: 18 }} />
        </Box>
      </Tooltip>
    </Box>
  );
}

export function TransferOptions({
  catalog,
  form,
  onChange,
  sourceValid,
  onBound,
  disabled,
  submitted,
}: {
  sourceValid: boolean;
  onBound: (task: number) => void;
  disabled: boolean;
  submitted: boolean;
  catalog: QueueCatalog;
  form: TransferForm;
  onChange: (next: Partial<TransferForm>) => void;
}) {
  useI18n();
  const canSync =
    form.direction === "OSS_TO_OSS" || form.direction === "OSS_TO_LOCAL";
  const syncing = canSync && form.mode === "sync";
  const syncPolicy = (policy: ConflictPolicy) =>
    policy === "OVERWRITE_CHANGED" || policy === "OVERWRITE_SIZE";
  const intervals = [
    ...new Set([15, 60, 360, 720, 1440, 10080, Number(form.reconcileMinutes)]),
  ].sort((a, b) => a - b);
  return (
    <Box
      sx={{
        display: "grid",
        gap: 1.5,
        gridTemplateColumns: "minmax(0,1fr)",
        "& > .MuiFormControl-root > .MuiInputBase-root": { flexGrow: 1 },
        "& .MuiSelect-select": {
          whiteSpace: "normal",
          height: "auto",
          overflowWrap: "anywhere",
        },
        "@container transfer (min-width: 520px)": {
          gridTemplateColumns: syncing
            ? "minmax(0,1fr) minmax(0,1.5fr) minmax(0,1fr)"
            : canSync
              ? "minmax(0,1fr) minmax(0,1.5fr)"
              : "1fr",
        },
      }}
    >
      {canSync && (
        <SelectField
          label={tr("执行方式")}
          value={form.mode}
          onChange={(event) => {
            const mode = event.target.value === "sync" ? "sync" : "once";
            onChange({
              mode,
              ...(mode === "sync" && !syncing
                ? { onceConflictPolicy: form.conflictPolicy }
                : {}),
              conflictPolicy:
                mode === "sync" && !syncPolicy(form.conflictPolicy)
                  ? "OVERWRITE_CHANGED"
                  : form.conflictPolicy,
            });
          }}
        >
          <MenuItem value="once">{tr("一次性迁移")}</MenuItem>
          <MenuItem value="sync">{tr("持续同步")}</MenuItem>
        </SelectField>
      )}
      <TransferSelect
        label={tr("目标已存在时")}
        value={form.conflictPolicy}
        onChange={(e) =>
          onChange({ conflictPolicy: e.target.value as ConflictPolicy })
        }
        hintLabel={tr("覆盖规则")}
        hint={conflictPolicyHelp(form.conflictPolicy, syncing)}
      >
        {conflictPolicies
          .filter((policy) => !syncing || syncPolicy(policy))
          .map((policy) => (
            <MenuItem key={policy} value={policy}>
              {conflictPolicyLabel(policy)}
            </MenuItem>
          ))}
      </TransferSelect>
      {syncing && (
        <SelectField
          label={tr("补漏扫描")}
          value={form.reconcileMinutes}
          onChange={(event) =>
            onChange({ reconcileMinutes: event.target.value })
          }
        >
          {intervals.map((n) => (
            <MenuItem key={n} value={String(n)}>
              {period(n)}
            </MenuItem>
          ))}
        </SelectField>
      )}
      {syncing && !submitted && (
        <CreateCallback
          catalog={catalog}
          key={JSON.stringify([
            form.sourceAlias,
            form.sourceBucket.trim(),
            form.sourceMode,
            form.sourceSelection,
            form.callbackProvider,
            form.queue?.receiverId,
          ])}
          form={form}
          onChange={onChange}
          sourceValid={sourceValid}
          onBound={onBound}
          disabled={disabled}
        />
      )}
      <Box sx={{ gridColumn: "1 / -1", "&:empty": { display: "none" } }}>
        <TransferRisk form={form} catalog={catalog} />
      </Box>
    </Box>
  );
}
