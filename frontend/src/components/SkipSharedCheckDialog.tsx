import { useId, useState } from "react";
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
  Typography,
} from "@mui/material";
import { t, useI18n } from "../lib/i18n";
import { HelpDetails } from "./Common";

export const SHARED_CHECK_SKIPPED = "SHARED_STORAGE_CHECK_SKIPPED";

// A single shared check returns the same note on every binding. Keep
// individual failures and different results next to their own paths.
export function sharedCheckNote(
  bindings?: { valid: boolean; code?: string; message?: string }[],
) {
  if (!bindings || bindings.length < 2) return;
  const { code, message } = bindings[0];
  if (
    !message ||
    !code ||
    ![
      SHARED_CHECK_SKIPPED,
      "SHARED_STORAGE_VERIFIED",
      "SHARED_STORAGE_FINGERPRINT_VERIFIED",
    ].includes(code)
  )
    return;
  if (
    bindings.every((b) => b.valid && b.code === code && b.message === message)
  )
    return message;
}

/**
 * Creation and node changes share the same acknowledgement. A node change
 * skips the check only for the nodes it adds, regardless of earlier skips.
 */
export function SharedCheckOption({
  direction,
  scope,
  othersVerified = false,
  checked,
  disabled,
  onChange,
}: {
  direction?: string;
  scope: "create" | "join";
  othersVerified?: boolean;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}) {
  useI18n();
  const titleId = useId();
  const [open, setOpen] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const join = scope === "join";
  const download = direction === "OSS_TO_LOCAL";
  const risk = download
    ? t(
        "若挂载的目录不同，下载文件会分散到各节点。即使任务显示成功，文件也可能不全。",
      )
    : t("若挂载的目录不同，即使任务显示成功，也可能漏传文件或上传错误的副本。");

  return (
    <Box>
      <FormControlLabel
        control={
          <Checkbox
            checked={checked}
            disabled={disabled}
            onChange={(event) => {
              if (!event.target.checked) {
                onChange(false);
                return;
              }
              setConfirmed(false);
              setOpen(true);
            }}
          />
        }
        label={
          join
            ? t("跳过新节点的共享目录校验（不推荐）")
            : t("跳过共享目录校验（不推荐）")
        }
      />
      {checked ? (
        <Alert
          severity="warning"
          sx={{ mt: 1 }}
          data-testid={
            join ? "task-nodes-skip-shared-check" : "skip-shared-check-warning"
          }
        >
          {join ? t("已跳过新节点的共享目录校验。") : t("已跳过共享目录校验。")}{" "}
          {risk}
        </Alert>
      ) : (
        <>
          <Typography variant="caption" color="text.secondary" display="block">
            {!join && t("各节点须挂载同一目录，路径可以不同。")}{" "}
            {download
              ? t("下载目标必须可写，跳过校验仍会检查写入权限。")
              : t("只读源目录会自动抽样比对，通常无需跳过。")}
          </Typography>
          <HelpDetails summary={t("共享目录校验方式")}>
            {download
              ? t("各节点依次写入测试文件，由所有节点读取后删除。")
              : t(
                  "一个节点写入测试文件，所有节点读取后删除。若各节点都因只读、无写入权限或空间不足而无法写入，改为抽查最多 16 个文件的大小及首尾各 64 KiB。内容相同的不同副本也可能通过。",
                )}
          </HelpDetails>
        </>
      )}
      <Dialog
        open={open}
        onClose={() => setOpen(false)}
        aria-labelledby={titleId}
        maxWidth="sm"
        fullWidth
      >
        <DialogTitle id={titleId}>
          {join ? t("跳过新节点的共享目录校验？") : t("跳过共享目录校验？")}
        </DialogTitle>
        <DialogContent>
          <Typography variant="body2" sx={{ mb: 1 }}>
            {risk} {download && t("每个节点只检查自己目录中的同名文件。")}
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
            {join
              ? t("新节点接管失联节点的任务时也会跳过校验。")
              : t(
                  "节点失联后，自动接管时也会跳过校验。后续新增节点默认校验。",
                )}{" "}
            {join &&
              othersVerified &&
              t("其他节点在运行期间仍会校验共享目录。")}
          </Typography>
          <FormControlLabel
            control={
              <Checkbox
                checked={confirmed}
                onChange={(event) => setConfirmed(event.target.checked)}
              />
            }
            label={
              join
                ? t("我已确认新节点挂载的是同一份存储")
                : t("我已确认所有执行节点挂载的是同一份存储")
            }
          />
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setOpen(false)}>{t("取消")}</Button>
          <Button
            color="error"
            variant="contained"
            disabled={!confirmed || disabled}
            onClick={() => {
              setOpen(false);
              onChange(true);
            }}
          >
            {t("跳过校验")}
          </Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
}
