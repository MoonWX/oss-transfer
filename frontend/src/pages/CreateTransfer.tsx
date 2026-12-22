import { groupedCardRadius, radii } from "../theme";
import { t as tr, useI18n, getLocale } from "../lib/i18n";
import { Link, useLocation } from "react-router-dom";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  AlertTitle,
  Autocomplete,
  Box,
  Button,
  Chip,
  Checkbox,
  CircularProgress,
  Divider,
  IconButton,
  LinearProgress,
  MenuItem,
  Paper,
  Stack,
  Tab,
  Tabs,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  AddRounded,
  ArrowForwardRounded,
  PlayArrowRounded,
  CheckCircleOutlineRounded,
  CloudUploadOutlined,
  CodeRounded,
  DeleteOutlineRounded,
  ExpandMoreRounded,
  RefreshRounded,
  RocketLaunchOutlined,
  TuneRounded,
} from "@mui/icons-material";
import { api, useApi, useNotify } from "../lib/api";
import { bindingFor, useQueueCatalog } from "../lib/queues";
import { RemoveDraftDialog } from "../components/CreateCallback";
import {
  copyDraft,
  freshForm,
  isLocalDirection,
  cleanMappingFields,
  readDraft,
  saveDraft,
  clearSavedDraft,
  DRAFT_KEY,
  type Draft,
  type TransferForm,
  type Binding,
  type RangedDownload,
  type TaskTemplate,
} from "../lib/transferDraft";
import {
  criteriaPayload,
  parseURLs,
  validateURLItems,
} from "../lib/transferCriteria";
import { TransferOptions, TransferSelect } from "../components/TransferOptions";
import { TransferCriteria } from "../components/TransferCriteria";
import {
  EndpointCard,
  directionTitle,
  URLFields,
} from "../components/TransferEndpoints";
import type { NodeDisplay } from "../lib/nodeRegistry";
import { useNodeLabels } from "../lib/workerStatus";
import { formatBytes, PageHeader } from "../components/Common";
import {
  definitelyRejected,
  hasProbeDetail,
  problemSummary,
  TransferProblem,
} from "../components/TransferProblem";
import { TaskBandwidthField } from "../components/TaskBandwidthField";
import { TaskRequestLimitsFields } from "../components/TaskRequestLimitsFields";
import {
  parseTaskRequestLimits,
  validateTaskRequestLimits,
} from "../lib/taskRequestLimits";
import {
  formatTaskBandwidth,
  parseTaskBandwidth,
  validateTaskBandwidth,
} from "../lib/taskBandwidth";
import {
  buildKeyMapping,
  mappingLabel,
  mapDestinationKey,
  validateDownloadMapping,
  mappingModes,
  validateOssKeyMapping,
  type OssKeyMappingMode,
} from "../lib/ossKeyMapping";
import SelectField from "../components/SelectField";
import {
  SHARED_CHECK_SKIPPED,
  sharedCheckNote,
  SharedCheckOption,
} from "../components/SkipSharedCheckDialog";
import { conflictPolicyLabel } from "../lib/conflictPolicy";
import { OssFields, type Connection } from "../components/StorageFields";
type Node = NodeDisplay & {
  executionNodeIp: string;
  label?: string;
  hostname?: string;
  localIps?: string[];
  connectionAddress?: string;
  reachable: boolean;
  localTransferSupported: boolean;
};
function isAbsoluteAgentPath(value: string) {
  if (value.startsWith("/")) return true;
  return (
    /^[A-Za-z]:[\\/]/.test(value) || /^\\\\[^\\]+\\[^\\]+(?:\\|$)/.test(value)
  );
}

type Precheck = {
  valid: boolean;
  nodeBindings: Array<
    Binding & {
      valid: boolean;
      message?: string;
      code?: string;
      pathType?: string;
      freeBytes?: number;
    }
  >;
  /**
   * The Master's reasons for refusing rows, numbered by row ("1: …"): a node
   * that failed, or the row itself (a storage connection, a bucket name, a
   * bandwidth share). Older Masters omit them.
   */
  validationErrors?: string[];
  /** The number of rows checked, set here, to name rows in a batch. */
  rows?: number;
};
type Submission = {
  severity: "success" | "warning" | "error";
  title: string;
  message: string;
  details?: string[];
  taskIds?: number[];
};
type Payload = Record<string, unknown>;
// The Master's binding code for a download destination on an Agent too old
// to check whether it can write there.
const WRITE_NOT_CHECKED = "LOCAL_PATH_WRITE_NOT_CHECKED";
// A binding that passed without everything having been checked.
const uncheckedBinding = (binding: { valid: boolean; code?: string }) =>
  binding.valid &&
  (binding.code === SHARED_CHECK_SKIPPED || binding.code === WRITE_NOT_CHECKED);
const localUploadMode = (nodeCount: number) =>
  nodeCount > 1 ? "balanced" : "affinity";
const distributionLabel = (mode: string | undefined, direction?: string) =>
  mode === "balanced"
    ? tr("均衡分发")
    : direction === "LOCAL_TO_OSS"
      ? tr("单节点执行")
      : tr("亲和分发");
const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e));
/**
 * The Master's reasons for refused rows. Creation and its preflight number
 * them from 1 ("2: …"): a batch names the row, a single row needs no number.
 */
const rowProblems = (problems: unknown, rows: number) =>
  (Array.isArray(problems) ? problems : []).map((item) => {
    const text = typeof item === "string" ? item : JSON.stringify(item);
    const numbered = /^(\d+): ([\s\S]*)$/.exec(text);
    if (!numbered) return text;
    return rows > 1
      ? tr("第 {value1} 项：", { value1: numbered[1] }) + numbered[2]
      : numbered[2];
  });

function validateOssDestination(
  sourceAlias: unknown,
  sourceBucket: unknown,
  destinationAlias: unknown,
  destinationBucket: unknown,
  context = "",
) {
  const alias = (value: unknown) =>
    typeof value === "string" && value.trim() ? value.trim() : "default";
  if (
    typeof sourceBucket === "string" &&
    typeof destinationBucket === "string" &&
    sourceBucket.trim() === destinationBucket.trim() &&
    alias(sourceAlias) === alias(destinationAlias)
  )
    throw new Error(
      tr("{value1}源和目标不能是同一存储桶，请选择其他目标存储桶。", {
        value1: context,
      }),
    );
}

function validateRangedDownload(value: unknown, localDestination: boolean) {
  if (value == null) return;
  if (value !== "auto" && value !== "off")
    throw new Error(tr("rangedDownload 必须是 auto 或 off。"));
  if (value === "off" && !localDestination)
    throw new Error(
      tr(
        "仅目标为本地目录（OSS_TO_LOCAL）的任务可以设置 rangedDownload: off。",
      ),
    );
}

const pairGrid = {
  display: "grid",
  gap: 1.5,
  gridTemplateColumns: { xs: "1fr", sm: "repeat(2,minmax(0,1fr))" },
  "& > *": { minWidth: 0 },
};

export default function CreateTransfer() {
  const location = useLocation();
  const copyId = location.state?.copyTaskId;
  // Opening a copy never replaces a pending create request or another
  // in-progress draft. Browser reloads restore edits within this history entry.
  const storageKey = copyId ? DRAFT_KEY + ":copy:" + location.key : DRAFT_KEY;
  return (
    <DraftLoader key={storageKey} storageKey={storageKey} copyId={copyId} />
  );
}

function DraftLoader({
  storageKey,
  copyId,
}: {
  storageKey: string;
  copyId?: number;
}) {
  useI18n();
  const [saved] = useState(() => readDraft(storageKey));
  const path =
    !saved && copyId ? "/api/master/tasks/" + copyId + "/template" : null;
  const template = useApi<{ data: TaskTemplate }>(path);
  if (path) {
    if (template.error)
      return (
        <Alert
          severity="error"
          action={
            <Button component={Link} to="/tasks">
              {tr("查看迁移任务")}
            </Button>
          }
        >
          {template.error}
        </Alert>
      );
    if (!template.data) return <LinearProgress />;
    const copy = copyDraft(template.data.data);
    if (!copy)
      return <Alert severity="error">{tr("无法读取任务配置。")}</Alert>;
    return (
      <TransferEditor
        initialDraft={copy}
        storageKey={storageKey}
        restored={false}
      />
    );
  }
  return (
    <TransferEditor
      initialDraft={saved}
      storageKey={storageKey}
      restored={Boolean(saved)}
    />
  );
}

function TransferEditor({
  initialDraft,
  storageKey,
  restored,
}: {
  initialDraft: Draft | null;
  storageKey: string;
  restored: boolean;
}) {
  useI18n();
  const connections = useApi<{ configs: Connection[] }>(
    "/api/master/s3-config",
  );
  const localNodes = useApi<{ data: { nodes: Node[] } }>(
    "/api/master/local-nodes",
  );
  const notify = useNotify();
  const [draftRestored, setDraftRestored] = useState(restored);
  const [tab, setTab] = useState(initialDraft?.tab ?? 0);
  const [form, setForm] = useState<TransferForm>(
    () => initialDraft?.form ?? freshForm(),
  );
  const [busy, setBusy] = useState<"create" | "validate" | null>(null);
  const [precheck, setPrecheck] = useState<Precheck | null>(null);
  const precheckRequest = useRef<string | null>(null);
  const [submission, setSubmission] = useState<Submission | null>(null);
  const [submitted, setSubmitted] = useState(false);
  const [batchKind, setBatchKind] = useState<"buckets" | "tasks" | "local">(
    initialDraft?.batchKind ?? "buckets",
  );
  const [batchFormat, setBatchFormat] = useState<"json" | "csv">(
    initialDraft?.batchFormat ?? "json",
  );
  const [batchText, setBatchText] = useState(initialDraft?.batchText ?? "");
  const [optionsOpen, setOptionsOpen] = useState(false);
  const submittedDraft = useRef(false);
  const submissionInFlight = useRef(false);
  const pendingRequest = useRef(initialDraft?.pendingRequest);
  const defaultNodeSelection = useRef<string[] | null>(null);
  useEffect(() => {
    if (
      ((submitted || submittedDraft.current) && !pendingRequest.current) ||
      (JSON.stringify({ ...form, eligibleWorkerNodes: null }) ===
        JSON.stringify(freshForm()) &&
        (form.eligibleWorkerNodes === null ||
          form.eligibleWorkerNodes === defaultNodeSelection.current) &&
        !batchText)
    ) {
      clearSavedDraft(storageKey);
      return;
    }
    const draft: Draft = {
      version: 1,
      form,
      tab,
      batchKind,
      batchFormat,
      batchText,
      pendingRequest: pendingRequest.current,
    };
    saveDraft(storageKey, draft);
  }, [form, tab, batchKind, batchFormat, batchText, submitted]);
  const configs = connections.data?.configs ?? [];
  // A restored draft can outlive a connection. Only use selections that
  // still exist, and keep the draft intact while the list loads.
  const sourceConnection = configs.find((c) => c.alias === form.sourceAlias);
  const destinationConnection = configs.find(
    (c) => c.alias === form.destinationAlias,
  );
  const nodes = localNodes.data?.data?.nodes ?? [];
  const resolveNode = useNodeLabels();
  const nodeLabel = (id: string) => {
    const node = nodes.find((item) => item.executionNodeIp === id);
    return resolveNode(id, node);
  };
  const availableLocalNodes = nodes.filter(
    (node) => node.reachable && node.localTransferSupported,
  );
  const nextLocalNode = availableLocalNodes.find(
    (node) =>
      !form.bindings.some(
        (binding) => binding.executionNodeIp === node.executionNodeIp,
      ),
  );
  useEffect(() => {
    if (!localNodes.data || form.eligibleWorkerNodes !== null) return;
    const available = (localNodes.data.data?.nodes ?? [])
      .filter((node) => node.reachable)
      .map((node) => node.executionNodeIp);
    defaultNodeSelection.current = available;
    setForm((current) =>
      current.eligibleWorkerNodes !== null
        ? current
        : { ...current, eligibleWorkerNodes: available },
    );
  }, [localNodes.data, form.eligibleWorkerNodes]);
  const selectedWorkerNodes =
    form.eligibleWorkerNodes ??
    nodes.filter((node) => node.reachable).map((node) => node.executionNodeIp);
  const unavailableSelection = selectedWorkerNodes.some(
    (ip) =>
      !nodes.some((node) => node.executionNodeIp === ip && node.reachable),
  );
  const local = isLocalDirection(form.direction);
  const requiresPrecheck = tab === 0 ? local : batchKind === "local";
  const sharedNote =
    tab === 0 ? sharedCheckNote(precheck?.nodeBindings) : undefined;
  const precheckUnchecked = !!precheck?.nodeBindings.some(
    (binding) => binding.code === SHARED_CHECK_SKIPPED,
  );
  // A refused preflight in which every node passed refused a row itself.
  const precheckNodeFailed = !!precheck?.nodeBindings.some(
    (binding) => !binding.valid,
  );
  const precheckProblems = precheck
    ? rowProblems(precheck.validationErrors, precheck.rows ?? 1)
    : [];
  const criteria = tab === 0 ? form.criteria : undefined;
  const detailedProbe = precheckProblems.some(hasProbeDetail);
  const precheckWriteUnchecked = !!precheck?.nodeBindings.some(
    (binding) => binding.valid && binding.code === WRITE_NOT_CHECKED,
  );
  // Imported subtasks with a marker, numbered from 1. The marker is not used:
  // a v4.0 marker names the upload that ended last, not a point before which
  // every object is done, so the scan does not resume there.
  const batchMarkerRows = useMemo(() => {
    if (tab !== 1 || batchKind !== "tasks") return [];
    try {
      const rows: unknown = JSON.parse(batchText);
      return Array.isArray(rows)
        ? rows.flatMap((row, index) =>
            row &&
            typeof row === "object" &&
            typeof row.marker === "string" &&
            row.marker !== ""
              ? [index + 1]
              : [],
          )
        : [];
    } catch {
      return [];
    }
  }, [tab, batchKind, batchText]);
  // Imported local rows that skip the shared check, numbered from 1.
  const batchSkippedRows = useMemo(() => {
    if (tab !== 1 || batchKind !== "local") return [];
    try {
      const rows: unknown = JSON.parse(batchText);
      return Array.isArray(rows)
        ? rows.flatMap((row, index) =>
            row && typeof row === "object" && row.skipSharedCheck === true
              ? [index + 1]
              : [],
          )
        : [];
    } catch {
      return [];
    }
  }, [tab, batchKind, batchText]);
  const effectiveDistributionMode =
    form.direction === "LOCAL_TO_OSS"
      ? localUploadMode(form.bindings.length)
      : form.distributionMode;
  const clearFeedback = (inputChanged = true) => {
    setPrecheck(null);
    precheckRequest.current = null;
    setSubmission(null);
    setSubmitted(false);
    if (inputChanged) submittedDraft.current = false;
  };
  const syncing = tab === 0 && form.mode === "sync";
  const catalog = useQueueCatalog(syncing ? form.queue : undefined, form);
  const direct = form.queue?.mode === "direct";
  const needsCallback =
    syncing &&
    (!catalog.ready ||
      (!direct &&
        !!(form.queue || form.callbackProvider) &&
        !form.callbackDraftId));
  const withCallback =
    tab === 0 && form.mode === "sync" && Boolean(form.callbackDraftId);
  const [sourceEdit, setSourceEdit] = useState<{
    id: string;
    patch?: Partial<TransferForm>;
  }>();
  const update = (patch: Partial<TransferForm>) => {
    const sourceChanged =
      ("queue" in patch &&
        (patch.queue?.mode === "receiver" || form.queue?.mode === "receiver") &&
        (patch.queue?.receiverId !== form.queue?.receiverId ||
          patch.queue?.mode !== form.queue?.mode)) ||
      (patch.sourceAlias !== undefined &&
        patch.sourceAlias !== form.sourceAlias) ||
      (patch.sourceBucket !== undefined &&
        patch.sourceBucket.trim() !== form.sourceBucket.trim()) ||
      (patch.sourceMode !== undefined &&
        patch.sourceMode !== form.sourceMode) ||
      (patch.sourceSelection !== undefined &&
        patch.sourceSelection !== form.sourceSelection) ||
      patch.mode === "once" ||
      patch.direction === "URL_TO_OSS" ||
      patch.direction === "LOCAL_TO_OSS";
    if (sourceChanged && form.callbackDraftId) {
      setSourceEdit({ id: form.callbackDraftId, patch });
      return;
    }
    applyEdit(patch, sourceChanged);
  };
  const applyEdit = (patch: Partial<TransferForm>, sourceChanged: boolean) => {
    setForm((current) => {
      const next = { ...current, ...patch };
      if (sourceChanged) {
        delete next.callbackDraftId;
        if (current.queue?.mode === "receiver") {
          delete next.callbackRuleId;
          if (!("queue" in patch))
            next.queue = { connectionId: "", mode: "receiver", channel: "" };
        }
      }
      if (patch.direction && patch.direction !== current.direction) {
        next.skipSharedCheck = false;
        // A source directory must never be silently reused as a write
        // destination, including switches via a third endpoint type.
        if (isLocalDirection(current.direction)) {
          next.bindings = [{ executionNodeIp: "", localPath: "" }];
        }
        if (
          current.direction === "OSS_TO_LOCAL" ||
          next.direction === "OSS_TO_LOCAL"
        ) {
          next.ossMappingMode = "PRESERVE";
        }
      }
      if (patch.sourceMode && patch.sourceMode !== current.sourceMode) {
        next.sourceSelection = "";
      }
      if (
        patch.ossMappingMode &&
        patch.ossMappingMode !== current.ossMappingMode
      ) {
        next.ossTargetPrefix = "";
        next.ossTargetKey = "";
      }
      return cleanMappingFields(next);
    });
    clearFeedback();
  };
  const setBinding = (index: number, patch: Partial<Binding>) =>
    update({
      bindings: form.bindings.map((binding, i) =>
        i === index ? { ...binding, ...patch } : binding,
      ),
    });
  const resetDraft = () => {
    pendingRequest.current = undefined;
    setOptionsOpen(false);
    setForm(freshForm());
    setTab(0);
    setBatchKind("buckets");
    setBatchFormat("json");
    setBatchText("");
    clearFeedback();
    setDraftRestored(false);
    clearSavedDraft(storageKey);
  };

  const buildRequest = (): Payload => {
    const urlSource = form.direction === "URL_TO_OSS";
    const sourceOss = !urlSource && form.direction !== "LOCAL_TO_OSS";
    const criteria = criteriaPayload(form.criteria);
    const destinationOss = form.direction !== "OSS_TO_LOCAL";
    if (sourceOss && (!sourceConnection || !form.sourceBucket.trim()))
      throw new Error(tr("请选择源存储连接并填写源存储桶。"));
    if (
      destinationOss &&
      (!destinationConnection || !form.destinationBucket.trim())
    )
      throw new Error(tr("请选择目标存储连接并填写目标存储桶。"));
    if (sourceOss && form.sourceMode !== "all" && !form.sourceSelection)
      throw new Error(tr("请填写源对象前缀或对象 Key。"));
    const keyMapping = buildKeyMapping(
      form.sourceMode,
      form.sourceSelection,
      form.ossMappingMode,
      form.ossTargetPrefix,
      form.ossTargetKey,
    );
    if (form.direction === "OSS_TO_LOCAL")
      validateDownloadMapping(
        keyMapping,
        form.sourceMode === "object" ? form.sourceSelection : undefined,
      );
    const common = {
      ...criteria,
      callbackDraftId: withCallback ? form.callbackDraftId : undefined,
      sync:
        form.mode === "sync"
          ? {
              reconcileMinutes: Number(form.reconcileMinutes),
              queue:
                form.queue && catalog.profile
                  ? bindingFor(form.queue, catalog.profile.type)
                  : undefined,
            }
          : undefined,
      distributionMode: effectiveDistributionMode,
      requestLimits: parseTaskRequestLimits(form),
      taskBandwidthLimitMbps:
        parseTaskBandwidth(form.taskBandwidthLimitMbps) ?? undefined,
    };
    if (!local) {
      if (!selectedWorkerNodes.length)
        throw new Error(tr("请至少选择一个执行节点。"));
      if (unavailableSelection)
        throw new Error(tr("所选执行节点不可用，请刷新节点列表或重新选择。"));
      if (!urlSource)
        validateOssDestination(
          form.sourceAlias,
          form.sourceBucket,
          form.destinationAlias,
          form.destinationBucket,
        );
      return {
        ...common,
        ...(urlSource
          ? {
              direction: form.direction,
              sourceEndpoint: { type: "URL", urls: parseURLs(form.urls) },
            }
          : {
              sourceS3Alias: form.sourceAlias,
              sourceBucket: form.sourceBucket.trim(),
            }),
        destS3Alias: form.destinationAlias,
        destBucket: form.destinationBucket.trim(),
        prefix: form.sourceMode === "prefix" ? form.sourceSelection : undefined,
        objectKey:
          form.sourceMode === "object" ? form.sourceSelection : undefined,
        keyMapping,
        overwrite: form.conflictPolicy === "OVERWRITE",
        // SKIP and OVERWRITE keep the payload sent before the policy existed.
        conflictPolicy:
          form.conflictPolicy === "OVERWRITE_CHANGED" ||
          form.conflictPolicy === "OVERWRITE_SIZE"
            ? form.conflictPolicy
            : undefined,
        eligibleWorkerNodes: selectedWorkerNodes,
      };
    }
    if (
      form.bindings.some(
        (binding) =>
          !binding.executionNodeIp.trim() || !binding.localPath.trim(),
      )
    )
      throw new Error(tr("请填写每个执行节点及其本地绝对路径。"));
    if (
      form.bindings.some(
        (binding) => !isAbsoluteAgentPath(binding.localPath.trim()),
      )
    )
      throw new Error(tr("请输入执行节点上的绝对路径。"));
    if (
      new Set(form.bindings.map((binding) => binding.executionNodeIp.trim()))
        .size !== form.bindings.length
    )
      throw new Error(tr("同一个执行节点只能绑定一次。"));
    if (
      form.bindings.some(
        (binding) =>
          !availableLocalNodes.some(
            (node) => node.executionNodeIp === binding.executionNodeIp,
          ),
      )
    )
      throw new Error(tr("所选执行节点不可用，请刷新节点列表或重新选择。"));
    if (
      !sourceOss &&
      form.destinationMode !== "original" &&
      !form.destinationKey
    )
      throw new Error(tr("请填写目标对象 Key 或目标前缀。"));
    const skipSharedCheck = form.skipSharedCheck && form.bindings.length > 1;
    const localEndpoint = {
      type: "LOCAL",
      nodeBindings: form.bindings.map((binding) => ({
        executionNodeIp: binding.executionNodeIp.trim(),
        localPath: binding.localPath.trim(),
      })),
    };
    const ossEndpoint = sourceOss
      ? {
          type: "OSS",
          s3Alias: form.sourceAlias,
          bucket: form.sourceBucket.trim(),
          objectKey:
            form.sourceMode === "object" ? form.sourceSelection : undefined,
          prefix:
            form.sourceMode === "prefix" ? form.sourceSelection : undefined,
        }
      : {
          type: "OSS",
          s3Alias: form.destinationAlias,
          bucket: form.destinationBucket.trim(),
          objectKey:
            form.destinationMode === "object" ? form.destinationKey : undefined,
          prefix:
            form.destinationMode === "prefix" ? form.destinationKey : undefined,
        };
    return {
      ...common,
      direction: form.direction,
      conflictPolicy: form.conflictPolicy,
      sourceEndpoint: sourceOss ? ossEndpoint : localEndpoint,
      destinationEndpoint: sourceOss ? localEndpoint : ossEndpoint,
      // Keep the single-file request readable by earlier Masters.
      targetRelativePath:
        keyMapping?.mode === "EXACT_KEY" ? keyMapping.targetKey : undefined,
      keyMapping: keyMapping?.mode === "EXACT_KEY" ? undefined : keyMapping,
      // The default is omitted so requests stay unchanged for "auto".
      rangedDownload:
        form.direction === "OSS_TO_LOCAL" && form.rangedDownload === "off"
          ? "off"
          : undefined,
      // The Master refuses the skip without the explicit acknowledgement.
      skipSharedCheck: skipSharedCheck || undefined,
      skipSharedCheckAcknowledged: skipSharedCheck || undefined,
    };
  };

  const parseBatch = (): Payload[] => {
    if (!batchText.trim())
      throw new Error(tr("请填写任务数据或读取数据文件。"));
    let rows: unknown;
    if (batchKind === "buckets" && batchFormat === "csv") {
      rows = batchText
        .trim()
        .split(/\r?\n/)
        .filter((line) => line.trim())
        .map((line, index) => {
          const cells = line.split(",").map((cell) => cell.trim());
          const source = cells[0]?.split("/"),
            destination = cells[1]?.split("/");
          if (
            source?.length !== 2 ||
            destination?.length !== 2 ||
            !source.every(Boolean) ||
            !destination.every(Boolean)
          )
            throw new Error(
              tr(
                "第 {value1} 行格式错误，请使用“源连接/源桶,目标连接/目标桶”。",
                { value1: index + 1 },
              ),
            );
          if (cells[3] && !["true", "false"].includes(cells[3].toLowerCase()))
            throw new Error(
              tr("第 {value1} 行的覆盖选项必须是 true 或 false。", {
                value1: index + 1,
              }),
            );
          if (cells[4] && !["affinity", "balanced"].includes(cells[4]))
            throw new Error(
              tr("第 {value1} 行的分发模式必须是 affinity 或 balanced。", {
                value1: index + 1,
              }),
            );
          if (cells.length > 5)
            throw new Error(
              tr("第 {value1} 行超过 5 列，其他配置请使用 JSON 格式。", {
                value1: index + 1,
              }),
            );
          return {
            sourceS3Alias: source[0],
            sourceBucket: source[1],
            destS3Alias: destination[0],
            destBucket: destination[1],
            dateAfter: cells[2] || undefined,
            overwrite: cells[3]?.toLowerCase() === "true",
            distributionMode: cells[4] || "balanced",
          };
        });
    } else {
      try {
        rows = JSON.parse(batchText);
      } catch {
        throw new Error(tr("JSON 格式无效，请检查括号、双引号和逗号。"));
      }
    }
    if (!Array.isArray(rows) || rows.length === 0)
      throw new Error(tr("任务数据必须是非空数组。"));
    rows.forEach((row, index) => {
      if (!row || typeof row !== "object" || Array.isArray(row))
        throw new Error(
          tr("第 {value1} 项必须是任务对象。", { value1: index + 1 }),
        );
      try {
        validateTaskBandwidth(row.taskBandwidthLimitMbps);
        validateTaskRequestLimits(row.requestLimits);
        validateRangedDownload(
          row.rangedDownload,
          batchKind === "local" && row.direction === "OSS_TO_LOCAL",
        );
      } catch (error) {
        throw new Error(
          tr("第 {value1} 项：{value2}", {
            value1: index + 1,
            value2: (error as Error).message,
          }),
        );
      }
      if (batchKind === "local") {
        if (
          !["OSS_TO_LOCAL", "LOCAL_TO_OSS"].includes(row.direction) ||
          !row.sourceEndpoint ||
          !row.destinationEndpoint
        )
          throw new Error(
            tr(
              "第 {value1} 项的 direction 必须为 OSS_TO_LOCAL 或 LOCAL_TO_OSS，并提供 sourceEndpoint 和 destinationEndpoint。",
              { value1: index + 1 },
            ),
          );
        if (row.direction === "LOCAL_TO_OSS") {
          row.distributionMode = localUploadMode(
            Array.isArray(row.sourceEndpoint.nodeBindings)
              ? row.sourceEndpoint.nodeBindings.length
              : 1,
          );
        }
      } else if (row.direction === "URL_TO_OSS") {
        if (
          batchKind !== "buckets" ||
          !row.destBucket ||
          row.sourceEndpoint?.type !== "URL" ||
          !Array.isArray(row.sourceEndpoint.urls) ||
          !row.sourceEndpoint.urls.length
        )
          throw new Error(
            tr("第 {n} 项需要 URL 清单和目标桶。", { n: index + 1 }),
          );
        try {
          validateURLItems(row.sourceEndpoint.urls);
        } catch (error) {
          throw new Error(
            tr("第 {value1} 项：{value2}", {
              value1: index + 1,
              value2: errorText(error),
            }),
          );
        }
      } else if (!row.sourceBucket || !row.destBucket)
        throw new Error(
          tr("第 {value1} 项必须填写 sourceBucket 和 destBucket。", {
            value1: index + 1,
          }),
        );
      else if (row.direction && row.direction !== "OSS_TO_OSS")
        throw new Error(
          tr("第 {value1} 项涉及本地路径，请选择“本地迁移请求”。", {
            value1: index + 1,
          }),
        );
      if (batchKind !== "local" || row.direction === "OSS_TO_LOCAL") {
        try {
          validateOssKeyMapping(row, batchKind);
        } catch (error) {
          throw new Error(
            tr("第 {value1} 项：{value2}", {
              value1: index + 1,
              value2: errorText(error),
            }),
          );
        }
      }
      if (batchKind !== "local") {
        validateOssDestination(
          row.sourceS3Alias,
          row.sourceBucket,
          row.destS3Alias,
          row.destBucket,
          tr("第 {value1} 项：", { value1: index + 1 }),
        );
      }
    });
    return rows as Payload[];
  };

  const applyUploadPrecheck = (checked: Precheck): Precheck => {
    if (tab !== 0 || form.direction !== "LOCAL_TO_OSS") return checked;
    const nodeBindings = checked.nodeBindings.map((binding) => {
      if (form.bindings.length > 1 && binding.pathType === "FILE")
        return {
          ...binding,
          valid: false,
          code: "SINGLE_FILE_REQUIRES_ONE_NODE",
          message: tr("单文件上传请只保留一个执行节点。"),
        };
      if (
        form.destinationMode === "object" &&
        binding.valid &&
        binding.pathType === "DIRECTORY"
      )
        return {
          ...binding,
          valid: false,
          message: tr(
            "源路径是目录。请选择“保留源文件名 / 相对路径”或“添加目标前缀”；指定对象 Key 仅适用于单文件。",
          ),
        };
      return binding;
    });
    return {
      ...checked,
      nodeBindings,
      valid: checked.valid && nodeBindings.every((binding) => binding.valid),
    };
  };

  function clearConsumedAddress(current: TransferForm) {
    const next = { ...current };
    delete next.callbackDraftId;
    if (next.queue?.mode !== "receiver") delete next.callbackProvider;
    delete next.callbackRuleId;
    return next;
  }
  // A lost HTTP response or a second tab can leave a consumed draft here.
  // Show the real owner. Preserve edits made since the original request.
  const onCallbackBound = (owner: number) => {
    // The draft lookup can beat both other requests on a fresh page.
    if (
      !withCallback ||
      submitted ||
      submissionInFlight.current ||
      connections.loading ||
      (form.queue && catalog.loading) ||
      localNodes.loading
    )
      return;
    let same = false;
    if (pendingRequest.current) {
      try {
        const path = local
          ? "/api/master/local-transfers"
          : "/api/master/add-buckets";
        same =
          JSON.stringify({ path, payload: [buildRequest()] }) ===
          pendingRequest.current.fingerprint;
      } catch {
        // Changing a connection or Agent can invalidate this form on reload.
      }
    }
    pendingRequest.current = undefined;
    submittedDraft.current = same;
    setSubmitted(same);
    if (same) clearSavedDraft(storageKey);
    setPrecheck(null);
    precheckRequest.current = null;
    setForm(clearConsumedAddress);
    setDraftRestored(false);
    setSubmission({
      severity: same ? "success" : "warning",
      title: same ? tr("迁移任务已提交") : tr("提交结果待核对"),
      message: tr("回调已绑定任务 #{id}。", { id: owner }),
      taskIds: [owner],
    });
  };
  const submit = async (validateOnly = false) => {
    if (submissionInFlight.current || submitted || needsCallback) return;
    submissionInFlight.current = true;
    setSubmission(null);
    let payload: Payload[];
    try {
      payload = tab === 0 ? [buildRequest()] : parseBatch();
    } catch (e) {
      setSubmission({
        severity: "error",
        title: tr("任务配置无效"),
        message: errorText(e),
      });
      submissionInFlight.current = false;
      return;
    }
    const isLocal = requiresPrecheck;
    const checkedRequest = JSON.stringify(payload);
    if (
      !validateOnly &&
      isLocal &&
      (!precheck?.valid || precheckRequest.current !== checkedRequest)
    ) {
      notify(tr("请先通过预检，再创建任务。"), "warning");
      submissionInFlight.current = false;
      return;
    }
    setBusy(validateOnly ? "validate" : "create");
    try {
      if (validateOnly) {
        setPrecheck(null);
        precheckRequest.current = null;
        const response = await api<{ data: Precheck }>(
          "/api/master/local-transfers/validate",
          { method: "POST", body: payload },
        );
        const checked = {
          ...applyUploadPrecheck(response.data),
          rows: payload.length,
        };
        setPrecheck(checked);
        precheckRequest.current = checked.valid ? checkedRequest : null;
        // A skipped check passes the paths, not the shared directory; an
        // older Agent passes the path without checking that it can write.
        const unchecked = checked.nodeBindings.some(
          (binding) => binding.code === SHARED_CHECK_SKIPPED,
        );
        const [reason] = rowProblems(checked.validationErrors, payload.length);
        const writeUnchecked = checked.nodeBindings.some(
          (binding) => binding.valid && binding.code === WRITE_NOT_CHECKED,
        );
        if (reason && hasProbeDetail(reason)) return;
        notify(
          checked.valid
            ? unchecked
              ? tr("路径预检通过，共享目录未校验")
              : writeUnchecked
                ? tr("路径预检通过，未检查目录是否可写")
                : tr("所有节点预检通过")
            : checked.nodeBindings.some((binding) => !binding.valid) || !reason
              ? tr("预检完成，存在未通过的节点。")
              : tr("预检未通过：{reason}", {
                  reason: problemSummary(reason, criteria),
                }),
          checked.valid && !unchecked && !writeUnchecked
            ? "success"
            : "warning",
        );
        return;
      }
      const path = isLocal
        ? "/api/master/local-transfers"
        : tab === 1 && batchKind === "tasks"
          ? "/api/master/import"
          : "/api/master/add-buckets";
      const fingerprint = JSON.stringify({ path, payload });
      const replay = pendingRequest.current?.fingerprint === fingerprint;
      if (!replay || !pendingRequest.current) {
        const bytes = crypto.getRandomValues(new Uint8Array(16));
        pendingRequest.current = {
          id: Array.from(bytes, (byte) =>
            byte.toString(16).padStart(2, "0"),
          ).join(""),
          fingerprint,
        };
      }
      // Persist before sending: a lost response or page reload must retry the
      // same logical creation. A changed payload gets a new request identity.
      const draft: Draft = {
        version: 1,
        form,
        tab,
        batchKind,
        batchFormat,
        batchText,
      };
      saveDraft(storageKey, {
        ...draft,
        pendingRequest: pendingRequest.current,
      });
      const response = await api<Record<string, unknown>>(path, {
        method: "POST",
        body: payload,
        headers: { "Idempotency-Key": pendingRequest.current.id },
      });
      const result = (isLocal ? response.data : response) as Record<
        string,
        unknown
      >;
      const reported =
        result[
          isLocal
            ? "acceptedCount"
            : path.endsWith("/import")
              ? "importedCount"
              : "addedCount"
        ];
      const count = typeof reported === "number" ? reported : NaN;
      const partial =
        result.partial === true ||
        Number(result.unknownCount || 0) > 0 ||
        !Number.isFinite(count) ||
        count !== payload.length ||
        Number(result.rejectedCount || 0) > 0;
      if (
        isLocal &&
        (Number(result.rejectedCount || 0) > 0 ||
          (Array.isArray(result.validationErrors) &&
            result.validationErrors.length > 0))
      ) {
        setPrecheck(null);
        precheckRequest.current = null;
      }
      const problems = rowProblems(result.validationErrors, payload.length);
      if (definitelyRejected(result, reported, payload.length, replay)) {
        pendingRequest.current = undefined;
        saveDraft(storageKey, draft);
        setSubmission({
          severity: "error",
          title: tr("任务未创建"),
          message: problems[0],
          details: problems.slice(1),
        });
        setDraftRestored(false);
        return;
      }
      const rawIds =
        isLocal && Array.isArray(result.parentTaskIds)
          ? result.parentTaskIds
          : result.taskIds;
      const ids = Array.isArray(rawIds)
        ? [
            ...new Set(
              rawIds
                .map(Number)
                .filter((id) => Number.isSafeInteger(id) && id > 0),
            ),
          ]
        : [];
      const accepted = Array.isArray(result.acceptedNodeBindings)
        ? (result.acceptedNodeBindings as Array<{
            parentTaskId?: number;
            distributionMode?: string;
            nodeBindings?: Binding[];
          }>)
        : [];
      const details = accepted.map((item, index) =>
        tr("任务 #{value1} · {value2} · {value3} 个执行节点", {
          value1: item.parentTaskId ?? "—",
          value2: distributionLabel(
            item.distributionMode,
            String(payload[index]?.direction || ""),
          ),
          value3: item.nodeBindings?.length ?? 0,
        }),
      );
      details.push(...problems);
      if (partial)
        details.push(
          tr("部分任务可能已受理。重试前请核对任务列表，避免重复提交。"),
        );
      const message = tr("提交 {value1} 个任务，{value2}。{value3}{start}", {
        value1: payload.length,
        value2: Number.isFinite(count)
          ? tr("已受理 {value1} 个", { value1: count })
          : tr("服务端未确认受理数量"),
        value3: ids.length
          ? tr("任务 ID：{value1}。", { value1: ids.join(tr("、")) })
          : "",
        start: partial ? "" : tr("任务将自动执行。"),
      });
      setSubmission({
        severity: partial ? "warning" : "success",
        title: partial ? tr("提交结果待核对") : tr("迁移任务已提交"),
        message,
        details,
        taskIds: ids,
      });
      submittedDraft.current = true;
      if (!partial) {
        pendingRequest.current = undefined;
        if (withCallback) setForm(clearConsumedAddress);
      }
      setSubmitted(true);
      setDraftRestored(false);
      if (!partial) clearSavedDraft(storageKey);
      notify(
        partial ? tr("部分任务未确认，请核对提交结果") : tr("迁移任务已提交"),
        partial ? "warning" : "success",
      );
    } catch (e) {
      setSubmission({
        severity: "error",
        title: validateOnly ? tr("预检未通过") : tr("任务提交失败"),
        message: errorText(e),
        details: validateOnly
          ? undefined
          : [
              tr(
                "服务端可能已受理部分任务。重试前请核对任务列表，避免重复提交。",
              ),
            ],
      });
      if (validateOnly) setPrecheck(null);
    } finally {
      submissionInFlight.current = false;
      setBusy(null);
    }
  };

  const download = form.direction === "OSS_TO_LOCAL";
  const exampleKey =
    form.sourceMode === "object"
      ? form.sourceSelection
      : (form.sourceMode === "prefix" ? form.sourceSelection : "") + "01.jpg";
  const exampleTarget = mapDestinationKey(exampleKey, {
    mode: form.ossMappingMode,
    sourcePrefix: form.sourceSelection,
    targetPrefix: form.ossTargetPrefix,
    targetKey: form.ossTargetKey,
  });
  const namingFields = (
    <>
      <SelectField
        label={download ? tr("目标文件命名") : tr("目标对象命名")}
        value={form.ossMappingMode}
        onChange={(event) =>
          update({
            ossMappingMode: event.target.value as OssKeyMappingMode,
          })
        }
      >
        {mappingModes(form.sourceMode).map((mode) => (
          <MenuItem key={mode} value={mode}>
            {mappingLabel(mode, download)}
          </MenuItem>
        ))}
      </SelectField>
      {form.ossMappingMode !== "PRESERVE" && (
        <TextField
          required={form.ossMappingMode !== "REPLACE_PREFIX"}
          label={
            form.ossMappingMode === "EXACT_KEY"
              ? download
                ? tr("目标相对路径")
                : tr("目标对象 Key")
              : download
                ? tr("目标前缀")
                : tr("目标对象前缀")
          }
          value={
            form.ossMappingMode === "EXACT_KEY"
              ? form.ossTargetKey
              : form.ossTargetPrefix
          }
          onChange={(event) =>
            update(
              form.ossMappingMode === "EXACT_KEY"
                ? { ossTargetKey: event.target.value }
                : { ossTargetPrefix: event.target.value },
            )
          }
          placeholder={
            form.ossMappingMode === "EXACT_KEY"
              ? "archive/renamed.txt"
              : "archive/"
          }
        />
      )}
    </>
  );
  const localFields = (
    <>
      {localNodes.error && (
        <Alert
          severity="warning"
          action={
            <Button
              color="inherit"
              size="small"
              onClick={() => void localNodes.refresh()}
            >
              {tr("重试")}
            </Button>
          }
        >
          {tr("无法获取节点信息：")}
          {localNodes.error}
        </Alert>
      )}
      {localNodes.loading && !localNodes.data && <LinearProgress />}
      <Stack spacing={2.5}>
        <Stack spacing={0.5}>
          {form.bindings.map((binding, index) => {
            const selectedNode = nodes.find(
              (node) => node.executionNodeIp === binding.executionNodeIp,
            );
            return (
              <Box
                key={index}
                sx={{
                  border: "1px solid",
                  borderColor: "divider",
                  borderRadius: groupedCardRadius(index, form.bindings.length),
                  p: 2,
                }}
              >
                <Stack
                  direction="row"
                  alignItems="center"
                  justifyContent="space-between"
                  sx={{ mb: 2 }}
                >
                  <Typography variant="subtitle2">
                    {tr("执行节点 {index}", { index: index + 1 })}
                  </Typography>
                  {form.bindings.length > 1 && (
                    <IconButton
                      size="small"
                      aria-label={tr("移除执行节点 {value1}", {
                        value1: index + 1,
                      })}
                      onClick={() =>
                        update({
                          bindings: form.bindings.filter((_, i) => i !== index),
                        })
                      }
                    >
                      <DeleteOutlineRounded fontSize="small" />
                    </IconButton>
                  )}
                </Stack>
                <Stack spacing={2}>
                  <Autocomplete
                    options={Array.from(
                      new Set([
                        ...nodes.map((node) => node.executionNodeIp),
                        ...(binding.executionNodeIp
                          ? [binding.executionNodeIp]
                          : []),
                      ]),
                    )}
                    value={binding.executionNodeIp || null}
                    getOptionLabel={nodeLabel}
                    getOptionDisabled={(id) =>
                      !availableLocalNodes.some(
                        (node) => node.executionNodeIp === id,
                      ) ||
                      form.bindings.some(
                        (other, otherIndex) =>
                          otherIndex !== index && other.executionNodeIp === id,
                      )
                    }
                    onChange={(_, value) =>
                      setBinding(index, { executionNodeIp: value || "" })
                    }
                    noOptionsText={tr("暂无可用节点")}
                    renderOption={(props, ip) => {
                      const node = nodes.find(
                        (item) => item.executionNodeIp === ip,
                      );
                      const { key, ...optionProps } = props;
                      return (
                        <li {...optionProps} key={key}>
                          <Box sx={{ flex: 1 }}>{nodeLabel(ip)}</Box>
                          <Chip
                            size="small"
                            label={
                              node?.reachable && node?.localTransferSupported
                                ? tr("可用")
                                : tr("不可用")
                            }
                            color={
                              node?.reachable && node?.localTransferSupported
                                ? "success"
                                : "default"
                            }
                          />
                        </li>
                      );
                    }}
                    renderInput={(params) => (
                      <TextField
                        {...params}
                        required
                        label={tr("执行节点")}
                        placeholder={tr("选择执行节点")}
                      />
                    )}
                  />
                  <TextField
                    required
                    fullWidth
                    label={
                      form.direction === "LOCAL_TO_OSS"
                        ? tr("源文件或目录绝对路径")
                        : tr("目标目录绝对路径")
                    }
                    placeholder="/mnt/storage/transfer"
                    value={binding.localPath}
                    onChange={(e) =>
                      setBinding(index, { localPath: e.target.value })
                    }
                  />
                  {selectedNode &&
                    (!selectedNode.reachable ||
                      !selectedNode.localTransferSupported) && (
                      <Alert severity="warning">
                        {tr("节点不可达或不支持本地迁移，请检查节点状态。")}
                      </Alert>
                    )}
                </Stack>
              </Box>
            );
          })}
        </Stack>
        <Button
          variant="outlined"
          startIcon={<AddRounded />}
          sx={{ borderRadius: radii.pill }}
          disabled={
            !nextLocalNode ||
            form.bindings.some((binding) => !binding.executionNodeIp)
          }
          onClick={() => {
            if (!nextLocalNode) return;
            update({
              bindings: [
                ...form.bindings,
                {
                  executionNodeIp: nextLocalNode.executionNodeIp,
                  localPath: form.bindings[0]?.localPath || "",
                },
              ],
            });
          }}
        >
          {tr("添加共享存储节点")}
        </Button>
      </Stack>
      {form.bindings.length > 1 && (
        <SharedCheckOption
          scope="create"
          direction={form.direction}
          checked={form.skipSharedCheck}
          onChange={(skipSharedCheck) => update({ skipSharedCheck })}
        />
      )}
      {download && (
        <>
          <Box
            sx={
              form.ossMappingMode === "PRESERVE"
                ? { display: "grid" }
                : pairGrid
            }
          >
            {namingFields}
          </Box>
          {form.ossMappingMode !== "PRESERVE" &&
            exampleKey &&
            exampleTarget &&
            exampleTarget !== exampleKey &&
            (form.sourceMode !== "prefix" || form.sourceSelection) && (
              <Typography
                component="div"
                variant="caption"
                color="text.secondary"
                sx={{ overflowWrap: "anywhere", whiteSpace: "pre-wrap" }}
              >
                {exampleKey} → {exampleTarget}
              </Typography>
            )}
        </>
      )}
    </>
  );

  const sourceCard = (
    <EndpointCard
      source
      direction={form.direction}
      onChange={(direction) => update({ direction })}
    >
      {form.direction === "LOCAL_TO_OSS" ? (
        localFields
      ) : form.direction === "URL_TO_OSS" ? (
        <URLFields value={form.urls} onChange={(urls) => update({ urls })} />
      ) : (
        <>
          <OssFields
            side="源"
            configs={configs}
            connection={sourceConnection}
            bucket={form.sourceBucket}
            onAlias={(value) =>
              update({ sourceAlias: value, sourceBucket: "" })
            }
            onBucket={(value) => update({ sourceBucket: value })}
          />
          <Box sx={form.sourceMode === "all" ? { display: "grid" } : pairGrid}>
            <SelectField
              label={tr("迁移范围")}
              value={form.sourceMode}
              onChange={(e) =>
                update({
                  sourceMode: e.target.value as TransferForm["sourceMode"],
                })
              }
            >
              <MenuItem value="all">{tr("整个存储桶")}</MenuItem>
              <MenuItem value="prefix">{tr("按对象前缀筛选")}</MenuItem>
              <MenuItem value="object">{tr("单个对象")}</MenuItem>
            </SelectField>
            {form.sourceMode !== "all" && (
              <TextField
                required
                label={
                  form.sourceMode === "object"
                    ? tr("源对象 Key")
                    : tr("源对象前缀")
                }
                value={form.sourceSelection}
                onChange={(e) => update({ sourceSelection: e.target.value })}
                placeholder={
                  form.sourceMode === "object"
                    ? "backups/database.tar.gz"
                    : "backups/"
                }
                title={
                  form.sourceMode === "object"
                    ? tr("填写完整对象 Key，区分大小写。")
                    : tr("仅迁移 Key 以此前缀开头的对象，区分大小写。")
                }
              />
            )}
          </Box>
        </>
      )}
    </EndpointCard>
  );
  const destinationCard = (
    <EndpointCard
      direction={form.direction}
      onChange={(direction) => update({ direction })}
    >
      {form.direction === "OSS_TO_LOCAL" ? (
        localFields
      ) : (
        <>
          <OssFields
            side="目标"
            configs={configs}
            connection={destinationConnection}
            bucket={form.destinationBucket}
            onAlias={(value) =>
              update({ destinationAlias: value, destinationBucket: "" })
            }
            onBucket={(value) => update({ destinationBucket: value })}
          />
          {form.direction === "LOCAL_TO_OSS" ? (
            <>
              <SelectField
                label={tr("目标对象命名")}
                value={form.destinationMode}
                onChange={(e) =>
                  update({
                    destinationMode: e.target
                      .value as TransferForm["destinationMode"],
                  })
                }
              >
                <MenuItem value="original">
                  {tr("保留源文件名 / 相对路径")}
                </MenuItem>
                <MenuItem value="prefix">{tr("添加目标前缀")}</MenuItem>
                <MenuItem value="object">{tr("指定单文件目标 Key")}</MenuItem>
              </SelectField>
              {form.destinationMode !== "original" && (
                <TextField
                  required
                  label={
                    form.destinationMode === "object"
                      ? tr("目标对象 Key")
                      : tr("目标对象前缀")
                  }
                  value={form.destinationKey}
                  onChange={(e) => update({ destinationKey: e.target.value })}
                  placeholder={
                    form.destinationMode === "object"
                      ? "archive/backup.tar.gz"
                      : "backups/"
                  }
                />
              )}
            </>
          ) : (
            namingFields
          )}
        </>
      )}
    </EndpointCard>
  );

  const examples = () => {
    const uploadNodes = nodes
      .filter((node) => node.reachable)
      .slice(0, 2)
      .map((node) => ({
        executionNodeIp: node.executionNodeIp,
        localPath: "/mnt/storage/backups",
      }));
    if (uploadNodes.length === 0)
      uploadNodes.push({
        executionNodeIp: "10.0.0.10",
        localPath: "/mnt/storage/backups",
      });
    const sample =
      batchKind === "buckets"
        ? [
            {
              sourceS3Alias: configs[0]?.alias || "source",
              sourceBucket: "source-bucket",
              destS3Alias: configs[1]?.alias || "destination",
              destBucket: "destination-bucket",
              prefix: "backups/",
              keyMapping: {
                mode: "REPLACE_PREFIX",
                sourcePrefix: "backups/",
                targetPrefix: "archive/",
              },
              overwrite: false,
              distributionMode: "balanced",
            },
          ]
        : batchKind === "tasks"
          ? [
              {
                sourceS3Alias: configs[0]?.alias || "source",
                sourceBucket: "source-bucket",
                destS3Alias: configs[1]?.alias || "destination",
                destBucket: "destination-bucket",
                prefix: "backups/",
                startKey: "",
                endKey: "",
                workerNode: "",
                overwrite: false,
                keyMapping: {
                  mode: "ADD_PREFIX",
                  targetPrefix: "archive/",
                },
              },
            ]
          : [
              {
                direction: "OSS_TO_LOCAL",
                sourceEndpoint: {
                  type: "OSS",
                  s3Alias: configs[0]?.alias || "source",
                  bucket: "source-bucket",
                  prefix: "backups/",
                },
                destinationEndpoint: {
                  type: "LOCAL",
                  nodeBindings: [
                    {
                      executionNodeIp: nodes[0]?.executionNodeIp || "10.0.0.10",
                      localPath: "/mnt/storage/backups",
                    },
                  ],
                },
                conflictPolicy: "SKIP",
                distributionMode: "balanced",
              },
              {
                direction: "LOCAL_TO_OSS",
                sourceEndpoint: { type: "LOCAL", nodeBindings: uploadNodes },
                destinationEndpoint: {
                  type: "OSS",
                  s3Alias: configs[0]?.alias || "destination",
                  bucket: "destination-bucket",
                  prefix: "backups/",
                },
                conflictPolicy: "SKIP",
                distributionMode: localUploadMode(uploadNodes.length),
              },
            ];
    return batchKind === "buckets" && batchFormat === "csv"
      ? "source/source-bucket,destination/destination-bucket,,false,balanced"
      : JSON.stringify(sample, null, 2);
  };

  return (
    <Stack spacing={3}>
      <RemoveDraftDialog
        receiver={form.queue?.mode === "receiver"}
        id={
          sourceEdit?.id === form.callbackDraftId ? sourceEdit?.id : undefined
        }
        onCancel={() => setSourceEdit(undefined)}
        onRemoved={() => {
          setSourceEdit(undefined);
          if (!sourceEdit || sourceEdit.id !== form.callbackDraftId) return;
          if (sourceEdit.patch) applyEdit(sourceEdit.patch, true);
          else resetDraft();
        }}
      />
      <PageHeader
        inlineAction
        title={tr("创建迁移")}
        action={
          <Button
            component={Link}
            to="/tasks"
            sx={{
              minWidth: "min-content",
              lineHeight: 1.4,
              px: { xs: 0.5, sm: 2 },
              textWrap: "balance",
            }}
            endIcon={<ArrowForwardRounded />}
          >
            {tr("查看迁移任务")}
          </Button>
        }
      />
      <Tabs
        value={tab}
        onChange={(_, value) => {
          setTab(value);
          clearFeedback(false);
        }}
        aria-label={tr("创建方式")}
        sx={{ borderBottom: "1px solid", borderColor: "divider" }}
      >
        <Tab label={tr("配置迁移")} disabled={Boolean(busy)} />
        <Tab
          disabled={Boolean(busy)}
          label={tr("批量导入")}
          icon={<CodeRounded fontSize="small" />}
          iconPosition="start"
        />
      </Tabs>
      {draftRestored && (
        <Alert severity="info" onClose={() => setDraftRestored(false)}>
          {tr("已恢复当前标签页的草稿。预检结果未保存。")}
        </Alert>
      )}
      {draftRestored && initialDraft?.skippedSubmission && (
        <Alert severity="warning" data-testid="draft-skipped-submission">
          {tr(
            "上次提交跳过了共享目录校验，可能已受理。请先核对任务列表。原样重试时需再次勾选跳过，才能沿用原请求 ID。",
          )}
        </Alert>
      )}
      {connections.error && (
        <Alert
          severity="error"
          action={
            <Button color="inherit" onClick={() => void connections.refresh()}>
              {tr("重试")}
            </Button>
          }
        >
          {tr("无法加载存储连接：")}
          {connections.error}
        </Alert>
      )}
      {!connections.loading && !connections.error && configs.length === 0 && (
        <Alert
          severity="info"
          action={
            <Button component={Link} to="/storage" color="inherit">
              {tr("添加连接")}
            </Button>
          }
        >
          {tr("创建任务前需添加存储连接。")}
        </Alert>
      )}
      <Box
        component="form"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <Box
          component="fieldset"
          disabled={Boolean(busy)}
          sx={{ p: 0, m: 0, border: 0, minWidth: 0 }}
        >
          <Stack spacing={3}>
            {tab === 0 ? (
              <>
                <Box
                  sx={{
                    display: "grid",
                    gridTemplateColumns: {
                      xs: "1fr",
                      lg: "repeat(2,minmax(0,1fr))",
                    },
                    gap: 2.5,
                    alignItems: "stretch",
                  }}
                  data-testid="transfer-endpoints"
                >
                  {sourceCard}
                  {destinationCard}
                </Box>
                <Paper
                  variant="outlined"
                  sx={{
                    p: { xs: 2, md: 3 },
                    container: "transfer / inline-size",
                  }}
                >
                  <TransferOptions
                    catalog={catalog}
                    form={form}
                    onChange={update}
                    sourceValid={!!sourceConnection}
                    onBound={onCallbackBound}
                    disabled={!!busy}
                    submitted={submitted}
                  />
                </Paper>
                <TransferCriteria
                  rows={form.criteria}
                  onChange={(criteria) => update({ criteria })}
                />
                <Accordion
                  expanded={optionsOpen}
                  onChange={(_, open) => setOptionsOpen(open)}
                  disableGutters
                  elevation={0}
                  sx={{
                    border: "1px solid",
                    borderColor: "divider",
                    "&:before": { display: "none" },
                  }}
                >
                  <AccordionSummary
                    expandIcon={<ExpandMoreRounded />}
                    sx={{ px: 3 }}
                  >
                    <Stack direction="row" alignItems="center" spacing={1.5}>
                      <TuneRounded color="action" />
                      <Box>
                        <Typography fontWeight={600}>
                          {tr("迁移选项")}
                        </Typography>
                      </Box>
                    </Stack>
                  </AccordionSummary>
                  <AccordionDetails sx={{ px: { xs: 2, md: 3 }, pb: 3 }}>
                    <Box
                      sx={{
                        display: "grid",
                        gridTemplateColumns: { xs: "1fr", md: "1fr 1fr" },
                        gap: 2.5,
                      }}
                    >
                      {!local && (
                        <Stack
                          direction="row"
                          spacing={1}
                          alignItems="flex-start"
                          sx={{ gridColumn: "1 / -1" }}
                        >
                          <Autocomplete
                            multiple
                            disableCloseOnSelect
                            options={Array.from(
                              new Set([
                                ...nodes.map((node) => node.executionNodeIp),
                                ...selectedWorkerNodes,
                              ]),
                            )}
                            value={selectedWorkerNodes}
                            getOptionLabel={nodeLabel}
                            loading={localNodes.loading}
                            getOptionDisabled={(ip) =>
                              !nodes.some(
                                (node) =>
                                  node.executionNodeIp === ip && node.reachable,
                              )
                            }
                            onChange={(_, value) =>
                              update({ eligibleWorkerNodes: value })
                            }
                            noOptionsText={tr("暂无可用节点")}
                            renderOption={(props, ip, { selected }) => {
                              const { key, ...optionProps } = props;
                              const available = nodes.some(
                                (node) =>
                                  node.executionNodeIp === ip && node.reachable,
                              );
                              return (
                                <li
                                  key={key}
                                  {...optionProps}
                                  data-node-id={ip}
                                >
                                  <Checkbox checked={selected} sx={{ mr: 1 }} />
                                  {nodeLabel(ip)}
                                  {!available && tr(" · 不可用")}
                                </li>
                              );
                            }}
                            renderInput={(params) => (
                              <TextField
                                {...params}
                                label={tr("执行节点")}
                                error={
                                  !localNodes.loading &&
                                  (selectedWorkerNodes.length === 0 ||
                                    unavailableSelection ||
                                    !!localNodes.error)
                                }
                                helperText={
                                  localNodes.error
                                    ? tr("节点列表加载失败")
                                    : !localNodes.loading &&
                                        selectedWorkerNodes.length === 0
                                      ? tr("请至少选择一个执行节点")
                                      : !localNodes.loading &&
                                          unavailableSelection
                                        ? tr("所选节点不可用，请重新选择")
                                        : undefined
                                }
                              />
                            )}
                            sx={{ flex: 1, minWidth: 0 }}
                          />
                          <Tooltip title={tr("刷新执行节点")}>
                            <span>
                              <IconButton
                                aria-label={tr("刷新执行节点")}
                                onClick={localNodes.refresh}
                                disabled={localNodes.loading}
                                sx={{ mt: 1 }}
                              >
                                <RefreshRounded />
                              </IconButton>
                            </span>
                          </Tooltip>
                        </Stack>
                      )}
                      {form.direction !== "LOCAL_TO_OSS" && (
                        <TransferSelect
                          label={tr("节点分发方式")}
                          value={form.distributionMode}
                          onChange={(e) =>
                            update({
                              distributionMode: e.target
                                .value as TransferForm["distributionMode"],
                            })
                          }
                          hintLabel={tr("分发方式说明")}
                          hint={
                            local && form.bindings.length === 1
                              ? tr("仅在已绑定的节点上执行。")
                              : form.distributionMode === "affinity"
                                ? tr("优先使用固定节点。")
                                : tr("由可用节点分担任务。")
                          }
                        >
                          <MenuItem value="affinity">{tr("亲和分发")}</MenuItem>
                          <MenuItem value="balanced">{tr("均衡分发")}</MenuItem>
                        </TransferSelect>
                      )}
                      {form.direction === "OSS_TO_LOCAL" && (
                        <Box sx={{ minWidth: 0 }}>
                          <TransferSelect
                            label={tr("分段下载")}
                            value={form.rangedDownload}
                            onChange={(e) =>
                              update({
                                rangedDownload: e.target
                                  .value as RangedDownload,
                              })
                            }
                            hintLabel={tr("分段下载说明")}
                            hint={tr(
                              "自动模式并行下载 128 MiB 及以上的对象。内存或 GET 并发受限时可停用。",
                            )}
                          >
                            <MenuItem value="auto">
                              {tr("自动（默认）")}
                            </MenuItem>
                            <MenuItem value="off">{tr("停用")}</MenuItem>
                          </TransferSelect>
                          <Typography
                            component="p"
                            variant="caption"
                            color="text.secondary"
                            sx={{ mt: 0.5, mx: 1.75 }}
                          >
                            {tr("创建后不可更改。")}
                          </Typography>
                        </Box>
                      )}
                      <Box sx={{ gridColumn: "1 / -1" }}>
                        {form.direction !== "LOCAL_TO_OSS" && (
                          <Divider sx={{ mb: 2.5 }} />
                        )}
                        <Stack
                          direction="row"
                          spacing={1}
                          alignItems="baseline"
                          sx={{ mb: 2 }}
                        >
                          <Typography variant="subtitle2">
                            {tr("任务限速")}
                          </Typography>
                          <Typography variant="caption" color="text.secondary">
                            {tr("所有执行节点合计")}
                          </Typography>
                        </Stack>
                        <Box
                          sx={{
                            display: "grid",
                            gridTemplateColumns: {
                              xs: "1fr",
                              sm: "1fr 1fr",
                              lg: "repeat(4, minmax(0, 1fr))",
                            },
                            gap: 2,
                          }}
                        >
                          <TaskBandwidthField
                            value={form.taskBandwidthLimitMbps}
                            onChange={(taskBandwidthLimitMbps) =>
                              update({ taskBandwidthLimitMbps })
                            }
                          />
                          <TaskRequestLimitsFields
                            value={form}
                            onChange={(values) => update(values)}
                          />
                        </Box>
                      </Box>
                    </Box>
                  </AccordionDetails>
                </Accordion>
              </>
            ) : (
              <Paper variant="outlined" sx={{ p: { xs: 2.5, md: 3 } }}>
                <Stack spacing={2.5}>
                  <Box
                    sx={{
                      display: "grid",
                      gridTemplateColumns: { xs: "1fr", sm: "2fr 1fr" },
                      gap: 2,
                    }}
                  >
                    <SelectField
                      label={tr("导入类型")}
                      value={batchKind}
                      onChange={(e) => {
                        setBatchKind(e.target.value as typeof batchKind);
                        clearFeedback();
                      }}
                    >
                      <MenuItem value="buckets">
                        {tr("OSS 存储桶迁移")}
                      </MenuItem>
                      <MenuItem value="tasks">
                        {tr("OSS 子任务恢复 / 导入")}
                      </MenuItem>
                      <MenuItem value="local">{tr("本地迁移请求")}</MenuItem>
                    </SelectField>
                    <SelectField
                      label={tr("数据格式")}
                      value={batchKind === "buckets" ? batchFormat : "json"}
                      disabled={batchKind !== "buckets"}
                      onChange={(e) => {
                        setBatchFormat(e.target.value as typeof batchFormat);
                        clearFeedback();
                      }}
                    >
                      <MenuItem value="json">{tr("JSON 数组")}</MenuItem>
                      <MenuItem value="csv">{tr("逗号分隔文本")}</MenuItem>
                    </SelectField>
                  </Box>
                  {batchKind === "tasks" && (
                    <Alert severity="info">
                      {tr(
                        "从 startKey 之后重新扫描指定范围，不从断点继续。已有对象按冲突策略处理。workerNode 留空时自动分配。",
                      )}
                    </Alert>
                  )}
                  {batchKind === "buckets" && batchFormat === "csv" && (
                    <Alert severity="info">
                      {tr(
                        "每行一个任务，格式为“源连接/源桶,目标连接/目标桶,修改时间晚于,是否覆盖,分发模式”。后三项可留空。前缀、修改时间上限、目标命名和限速请用 JSON。",
                      )}
                    </Alert>
                  )}
                  <TextField
                    multiline
                    minRows={12}
                    maxRows={24}
                    fullWidth
                    label={tr("任务数据")}
                    value={batchText}
                    onChange={(e) => {
                      setBatchText(e.target.value);
                      clearFeedback();
                    }}
                    placeholder={examples()}
                    slotProps={{
                      input: {
                        sx: {
                          fontFamily: "var(--font-mono)",
                          fontSize: 13,
                          lineHeight: 1.8,
                        },
                      },
                    }}
                  />
                  <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
                    <Button
                      variant="outlined"
                      component="label"
                      startIcon={<CloudUploadOutlined />}
                    >
                      {tr("读取数据文件")}
                      <input
                        hidden
                        type="file"
                        accept=".json,.csv,.txt,application/json,text/plain,text/csv"
                        onChange={async (e) => {
                          const file = e.target.files?.[0];
                          if (file) {
                            try {
                              setBatchText(await file.text());
                              clearFeedback();
                            } catch (err) {
                              notify(errorText(err), "error");
                            }
                          }
                          e.target.value = "";
                        }}
                      />
                    </Button>
                    <Button
                      onClick={() => {
                        setBatchText(examples());
                        clearFeedback();
                      }}
                    >
                      {tr("填入示例")}
                    </Button>
                  </Stack>
                  {batchMarkerRows.length > 0 && (
                    <Alert
                      severity="warning"
                      data-testid="batch-marker-warning"
                    >
                      {tr(
                        "第 {rows} 项的 marker 将被忽略，扫描从 startKey 之后重新开始。",
                        { rows: batchMarkerRows.join(", ") },
                      )}
                    </Alert>
                  )}
                  {batchSkippedRows.length > 0 && (
                    <Alert
                      severity="warning"
                      data-testid="batch-skip-shared-check-warning"
                    >
                      {tr(
                        "第 {rows} 项跳过了共享目录校验，自动接管时也不校验。若节点挂载不同目录，可能漏传、上传错误的副本或将下载文件分散到各节点，任务仍可能显示成功。后续新增节点默认校验。",
                        { rows: batchSkippedRows.join(", ") },
                      )}
                    </Alert>
                  )}
                  <Accordion
                    disableGutters
                    elevation={0}
                    sx={{
                      bgcolor: "transparent",
                      "&:before": { display: "none" },
                    }}
                  >
                    <AccordionSummary expandIcon={<ExpandMoreRounded />}>
                      <Typography variant="body2" fontWeight={600}>
                        {tr("字段说明")}
                      </Typography>
                    </AccordionSummary>
                    <AccordionDetails>
                      {batchKind === "local" && (
                        <Typography
                          variant="body2"
                          color="text.secondary"
                          sx={{ lineHeight: 1.9, mb: 1 }}
                        >
                          {tr(
                            "skipSharedCheck：设为 true 跳过多节点共享目录校验，须同时设置 skipSharedCheckAcknowledged:true，表示已确认所有执行节点挂载的是同一份存储；后果同“配置迁移”中的“跳过共享目录校验（不推荐）”。",
                          )}
                        </Typography>
                      )}
                      <Typography
                        variant="body2"
                        color="text.secondary"
                        sx={{ lineHeight: 1.9 }}
                      >
                        {batchKind === "local"
                          ? tr(
                              "direction：OSS_TO_LOCAL 或 LOCAL_TO_OSS；sourceEndpoint / destinationEndpoint：OSS 端提供 type、s3Alias、bucket 和可选 objectKey / prefix；LOCAL 端提供 type、nodeBindings，多节点绑定必须访问同一份共享数据。LOCAL_TO_OSS 按节点数自动分发，单文件仅支持一个节点。可选 conflictPolicy、dateAfter、dateBefore、targetRelativePath；OSS_TO_LOCAL 可选 distributionMode 和 rangedDownload（auto 或 off，默认 auto）。taskBandwidthLimitMbps：任务带宽上限，单位 Mbps，0.1–1,000,000；省略或 null 表示仅使用节点限速。",
                            )
                          : tr(
                              "sourceS3Alias / destS3Alias：连接名称；sourceBucket / destBucket：存储桶；prefix：源前缀筛选，objectKey：单个源对象，二者互斥。{value1}keyMapping 省略或 null 保留完整源 Key；mode 可选 PRESERVE、ADD_PREFIX（targetPrefix）、REPLACE_PREFIX（sourcePrefix 与源筛选前缀一致，targetPrefix 可为空）、EXACT_KEY（仅单对象，targetKey）。ADD_PREFIX 末尾缺少 / 时补一个；REPLACE_PREFIX 字面替换且不补 /；所有 Key 和前缀均保留空格与斜杠。dateAfter / dateBefore：修改时间范围，格式 YYYY-MM-DDTHH:mm:ss；overwrite：是否覆盖；distributionMode：affinity 或 balanced。taskBandwidthLimitMbps：任务带宽上限，单位 Mbps，0.1–1,000,000；省略或 null 表示仅使用节点限速。",
                              {
                                value1:
                                  batchKind === "tasks"
                                    ? tr(
                                        "子任务也支持 sourceEndpoint.objectKey；使用 sourceEndpoint.prefix 时须设置 sourceEndpoint.prefixFilterEnabled:true，与顶层字段重复时值必须一致。可选 startKey、endKey、workerNode；marker 不会被使用。",
                                      )
                                    : tr("存储桶迁移会按源范围生成子任务。"),
                              },
                            )}
                      </Typography>
                    </AccordionDetails>
                  </Accordion>
                </Stack>
              </Paper>
            )}

            {precheck && (
              <Paper variant="outlined" sx={{ overflow: "hidden" }}>
                <Alert
                  severity={
                    precheck.valid &&
                    !precheckUnchecked &&
                    !precheckWriteUnchecked
                      ? "success"
                      : "warning"
                  }
                  sx={{ borderRadius: 0 }}
                >
                  <AlertTitle>
                    {precheck.valid
                      ? precheckUnchecked
                        ? tr("路径预检通过，共享目录未校验")
                        : precheckWriteUnchecked
                          ? tr("路径预检通过，未检查目录是否可写")
                          : tr("节点预检通过")
                      : precheckNodeFailed || precheckProblems.length === 0
                        ? tr("节点预检未通过")
                        : tr("预检未通过")}
                  </AlertTitle>
                  {sharedNote && (
                    <Typography variant="body2">{sharedNote}</Typography>
                  )}
                  {/* The reasons for refused rows, also those of no node. */}
                  {precheckProblems.map((problem, index) => (
                    <Typography
                      key={index}
                      component="div"
                      variant="body2"
                      sx={{ overflowWrap: "anywhere", mb: 0.5 }}
                    >
                      <TransferProblem message={problem} criteria={criteria} />
                    </Typography>
                  ))}
                  {!detailedProbe &&
                    tr(
                      "通过 {passed} / {total} 个节点配置。修改配置后需重新预检。",
                      {
                        passed: precheck.nodeBindings
                          .filter((binding) => binding.valid)
                          .length.toLocaleString(getLocale()),
                        total:
                          precheck.nodeBindings.length.toLocaleString(
                            getLocale(),
                          ),
                      },
                    )}
                </Alert>
                <Stack divider={<Divider />} sx={{ px: 2.5 }}>
                  {precheck.nodeBindings.map((binding, index) => (
                    <Stack
                      key={index}
                      direction={{ xs: "column", sm: "row" }}
                      justifyContent="space-between"
                      spacing={1}
                      sx={{ py: 2 }}
                    >
                      <Box>
                        <Typography variant="body2" fontWeight={600}>
                          {nodeLabel(binding.executionNodeIp)}
                        </Typography>
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          sx={{ overflowWrap: "anywhere" }}
                        >
                          {binding.localPath}
                        </Typography>
                        {!(
                          hasProbeDetail(binding.message) &&
                          precheckProblems.some((p) =>
                            p.endsWith(binding.message!),
                          )
                        ) &&
                          (!binding.valid ||
                            binding.pathType === "MISSING" ||
                            (!!binding.message && !sharedNote)) && (
                            <Typography
                              component="div"
                              variant="body2"
                              color={
                                !binding.valid
                                  ? "error.main"
                                  : uncheckedBinding(binding)
                                    ? "warning.main"
                                    : "text.secondary"
                              }
                            >
                              <TransferProblem
                                message={
                                  binding.valid &&
                                  !binding.code &&
                                  binding.freeBytes != null
                                    ? [
                                        binding.pathType === "MISSING" &&
                                          tr("将创建目录"),
                                        tr("可用空间：{size}", {
                                          size: formatBytes(binding.freeBytes),
                                        }),
                                      ]
                                        .filter(Boolean)
                                        .join(" · ")
                                    : binding.message ||
                                      binding.code ||
                                      tr(
                                        binding.valid
                                          ? "将创建目录"
                                          : "预检失败",
                                      )
                                }
                              />
                            </Typography>
                          )}
                      </Box>
                      <Chip
                        size="small"
                        color={
                          !binding.valid
                            ? "error"
                            : uncheckedBinding(binding)
                              ? "warning"
                              : "success"
                        }
                        label={
                          binding.valid && binding.code === SHARED_CHECK_SKIPPED
                            ? tr("未校验")
                            : binding.valid &&
                                binding.code === WRITE_NOT_CHECKED
                              ? tr("未检查写入")
                              : binding.valid
                                ? tr("通过{value1}", {
                                    value1:
                                      binding.pathType === "FILE"
                                        ? ` · ${tr("文件")}`
                                        : binding.pathType === "DIRECTORY"
                                          ? ` · ${tr("目录")}`
                                          : binding.pathType === "MISSING"
                                            ? ` · ${tr("将创建目录")}`
                                            : "",
                                  })
                                : tr("未通过")
                        }
                        sx={{ alignSelf: "flex-start" }}
                      />
                    </Stack>
                  ))}
                </Stack>
              </Paper>
            )}
            {submission && (
              <Alert
                severity={submission.severity}
                action={
                  submission.severity !== "error" ||
                  submission.taskIds?.length ? (
                    <Button
                      component={Link}
                      to={
                        submission.taskIds?.length === 1
                          ? `/tasks?taskId=${submission.taskIds[0]}`
                          : "/tasks"
                      }
                      color="inherit"
                      size="small"
                    >
                      {tr("查看任务")}
                    </Button>
                  ) : undefined
                }
              >
                <AlertTitle>{submission.title}</AlertTitle>
                <TransferProblem
                  message={submission.message}
                  criteria={criteria}
                />
                {(submission.taskIds?.length || 0) > 1 && (
                  <Stack direction="row" gap={1} flexWrap="wrap" sx={{ mt: 1 }}>
                    {submission.taskIds!.map((taskId) => (
                      <Button
                        component={Link}
                        to={`/tasks?taskId=${taskId}`}
                        color="inherit"
                        size="small"
                        key={taskId}
                      >
                        {tr("查看任务 #")}
                        {taskId}
                      </Button>
                    ))}
                  </Stack>
                )}
                {submission.details && submission.details.length > 0 && (
                  <Box component="ul" sx={{ pl: 2, mb: 0 }}>
                    {submission.details.map((detail, index) => (
                      <li key={index}>
                        <TransferProblem message={detail} criteria={criteria} />
                      </li>
                    ))}
                  </Box>
                )}
              </Alert>
            )}
            <Paper variant="outlined" sx={{ p: 2.5 }}>
              <Stack
                direction={{ xs: "column", md: "row" }}
                spacing={2}
                alignItems={{ md: "center" }}
                justifyContent="space-between"
              >
                <Box>
                  <Typography variant="subtitle2">
                    {tab === 0
                      ? directionTitle(form.direction)
                      : tr("批量创建迁移任务")}
                  </Typography>
                  <Typography variant="caption" color="text.secondary">
                    {tab === 0
                      ? `${conflictPolicyLabel(form.conflictPolicy)} · ${distributionLabel(effectiveDistributionMode, form.direction)}`
                      : tr("提交前请核对存储连接和迁移路径。")}
                    {tab === 0 &&
                    form.direction === "OSS_TO_LOCAL" &&
                    form.rangedDownload === "off"
                      ? tr(" · 分段下载已停用")
                      : ""}
                    {tab === 0 &&
                    form.skipSharedCheck &&
                    form.bindings.length > 1
                      ? tr(" · 已跳过共享目录校验")
                      : ""}
                    {tab === 0 &&
                    form.taskBandwidthLimitMbps.trim() &&
                    Number.isFinite(Number(form.taskBandwidthLimitMbps)) &&
                    Number(form.taskBandwidthLimitMbps) >= 0.1 &&
                    Number(form.taskBandwidthLimitMbps) <= 1_000_000
                      ? tr(" · 上限 {value1}", {
                          value1: formatTaskBandwidth(
                            Number(form.taskBandwidthLimitMbps),
                          ),
                        })
                      : ""}
                  </Typography>
                </Box>
                <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
                  <Tooltip
                    describeChild
                    title={tr("草稿仅保存在当前标签页。重置将清空表单。")}
                  >
                    <Button
                      disabled={Boolean(busy)}
                      onClick={() =>
                        form.callbackDraftId
                          ? setSourceEdit({ id: form.callbackDraftId })
                          : resetDraft()
                      }
                    >
                      {tr("重置草稿")}
                    </Button>
                  </Tooltip>
                  {requiresPrecheck && (
                    <Tooltip describeChild title={tr("检查执行节点和本地路径")}>
                      <span>
                        <Button
                          fullWidth
                          variant="outlined"
                          startIcon={
                            busy === "validate" ? (
                              <CircularProgress size={17} />
                            ) : (
                              <CheckCircleOutlineRounded />
                            )
                          }
                          disabled={Boolean(busy) || submitted || needsCallback}
                          onClick={() => void submit(true)}
                        >
                          {busy === "validate"
                            ? tr("正在预检")
                            : tr("运行预检")}
                        </Button>
                      </span>
                    </Tooltip>
                  )}
                  {submitted ? (
                    <Button
                      key="continue-configuration"
                      type="button"
                      variant="outlined"
                      onClick={(event) => {
                        event.preventDefault();
                        clearFeedback();
                      }}
                    >
                      {tr("继续配置任务")}
                    </Button>
                  ) : (
                    <Button
                      key="submit-migration"
                      type="submit"
                      variant="contained"
                      disabled={
                        Boolean(busy) ||
                        needsCallback ||
                        (requiresPrecheck && !precheck?.valid)
                      }
                      startIcon={
                        busy === "create" ? (
                          <CircularProgress size={17} color="inherit" />
                        ) : withCallback || (syncing && direct) ? (
                          <PlayArrowRounded />
                        ) : (
                          <RocketLaunchOutlined />
                        )
                      }
                    >
                      {busy === "create"
                        ? tr("正在提交")
                        : tab === 0
                          ? withCallback || direct
                            ? tr("创建并开始同步")
                            : tr("创建迁移任务")
                          : tr("导入任务")}
                    </Button>
                  )}
                </Stack>
              </Stack>
              {requiresPrecheck && !precheck?.valid && !submitted && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ display: "block", mt: 1.5 }}
                >
                  {tr("请先通过预检，再创建任务。")}
                </Typography>
              )}
            </Paper>
          </Stack>
        </Box>
      </Box>
    </Stack>
  );
}
