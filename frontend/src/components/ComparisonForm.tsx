import { useState, type FormEvent } from "react";
import { useSearchParams } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  FormControlLabel,
  IconButton,
  LinearProgress,
  MenuItem,
  Paper,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  CloudOutlined,
  FolderOutlined,
  LinkRounded,
  InfoOutlined,
  ArrowRightRounded,
  ArrowDropDownRounded,
} from "@mui/icons-material";
import { api, ApiError, useApi } from "../lib/api";
import { t, useI18n } from "../lib/i18n";
import { nodeName, type NodeRegistry } from "../lib/nodeRegistry";
import {
  criteriaPayload,
  parseURLs,
  type Criterion,
  type ObjectRule,
} from "../lib/transferCriteria";
import { EndpointChoices, URLFields } from "./TransferEndpoints";
import { TransferCriteria, RuleSummary } from "./TransferCriteria";
import { HelpDetails } from "./Common";
import SelectField from "./SelectField";
import {
  ComparisonTargets,
  boundOptions,
  preferredNode,
  type ComparisonGroupPlan,
  type BoundNode,
} from "./ComparisonTargets";

type Kind = "S3" | "LOCAL" | "URL";
export type Endpoint = {
  kind?: Kind;
  ref?: string;
  bucket?: string;
  root?: string;
};
export type Selection = {
  taskId: number;
  partition?: { targetTaskId: number; expected: number };
  sharedUnchecked?: boolean;
  filters?: ObjectRule[];
  modifiedFrom?: string;
  modifiedUntil?: string;
  startKey?: string;
  endKey?: string;
};
type TaskScope = {
  source?: Endpoint;
  destination?: Endpoint;
  sourceUrlCount?: number;
  nodes?: BoundNode[];
  sharedDirectory?: boolean;
  group?: ComparisonGroupPlan;

  sourceBucket: string;
  destBucket: string;
  sourcePrefix: string;
  destPrefix: string;
  scope: "prefix" | "object";
  selection: Selection;
};
export function ComparisonSelection({
  value,
  shared = false,
  compact = false,
}: {
  value: Selection;
  shared?: boolean;
  compact?: boolean;
}) {
  const { partition } = value;
  const taskLabel = partition
    ? partition.targetTaskId === value.taskId
      ? t("任务 #{id} · 原目标", { id: value.taskId })
      : t("任务 #{id} · 补传 #{target}", {
          id: value.taskId,
          target: partition.targetTaskId,
        })
    : shared
      ? t("任务 #{id} · 共享目录", { id: value.taskId })
      : t("任务 #{id}", { id: value.taskId });
  const warning =
    !compact && value.sharedUnchecked ? (
      <Alert severity="warning">
        {t("未验证共享目录。请手动选择节点，结果仅代表该节点可见的文件。")}
      </Alert>
    ) : null;
  const title =
    !compact && value.taskId ? (
      <Typography variant="body2" color="text.secondary">
        {taskLabel}
      </Typography>
    ) : null;
  const label = value.taskId
    ? t("任务 #{id} · 对象筛选", { id: value.taskId })
    : t("对象筛选");
  const rules = value.filters ?? [];
  if (
    !rules.length &&
    !value.startKey &&
    !value.endKey &&
    !value.modifiedFrom &&
    !value.modifiedUntil
  )
    return (
      <>
        {title}
        {warning}
      </>
    );
  const content = (
    <Stack gap={1} sx={{ overflowWrap: "anywhere" }}>
      {rules.length > 0 && <RuleSummary rules={rules} />}
      {value.startKey && (
        <Typography variant="body2" component="code">
          Key &gt; {value.startKey}
        </Typography>
      )}
      {value.endKey && (
        <Typography variant="body2" component="code">
          Key ≤ {value.endKey}
        </Typography>
      )}
      {value.modifiedFrom && (
        <Typography variant="body2">
          {t("修改时间不早于")} {value.modifiedFrom}
        </Typography>
      )}
      {value.modifiedUntil && (
        <Typography variant="body2">
          {t("修改时间早于")} {value.modifiedUntil}
        </Typography>
      )}
    </Stack>
  );
  if (compact || shared || partition || warning)
    return (
      <Stack gap={1}>
        {title}
        <HelpDetails summary={t("对象筛选")}>{content}</HelpDetails>
        {warning}
      </Stack>
    );
  if (rules.length > 3)
    return <HelpDetails summary={label}>{content}</HelpDetails>;
  return (
    <Stack gap={1}>
      <Typography variant="subtitle2">{label}</Typography>
      {content}
    </Stack>
  );
}

type Side = {
  kind: Kind;
  bucket: string;
  root: string;
  prefix: string;
  key: string;
};
function initialSide(params: URLSearchParams, name: "source" | "dest"): Side {
  return {
    kind: "S3",
    bucket: params.get(name + "Bucket") || "",
    root: "",
    prefix: params.get(name + "Prefix") || "",
    key: params.get(name + "Key") || "",
  };
}

function keyHint(value: string) {
  if (value !== value.trim())
    return t("首尾有空白字符。Key 按原样匹配，空白也会参与匹配。");
  if (value.startsWith("/")) return t("以 / 开头。对象 Key 通常不以 / 开头。");
}

function SideFields({
  source = false,
  side,
  change,
  single,
  bound,
  disabled,
  urls = "",
  setURLs,
  count,
}: {
  source?: boolean;
  side: Side;
  change: (value: Side) => void;
  single: boolean;
  bound: boolean;
  disabled: boolean;
  urls?: string;
  setURLs?: (text: string) => void;
  count?: number;
}) {
  const { locale } = useI18n();
  const title = source ? t("源端") : t("目标端");
  const local = side.kind === "LOCAL";
  const field = single ? "key" : "prefix";
  const inputLabel = single
    ? local
      ? source
        ? t("源相对路径")
        : t("目标相对路径")
      : source
        ? t("源对象 Key")
        : t("目标对象 Key")
    : source
      ? t("源前缀")
      : t("目标前缀");
  const choices = [
    {
      name: locale === "zh-CN" ? t("对象存储") : t("存储桶"),
      icon: <CloudOutlined />,
      next: "S3" as const,
    },
    { name: t("本地目录"), icon: <FolderOutlined />, next: "LOCAL" as const },
    ...(source
      ? [{ name: t("URL 清单"), icon: <LinkRounded />, next: "URL" as const }]
      : []),
  ];
  const fieldProps = {
    fullWidth: true,
    disabled,
    slotProps: {
      htmlInput: { readOnly: bound, spellCheck: false, autoCapitalize: "off" },
    },
  };
  return (
    <Box
      sx={{
        minWidth: 0,
        containerType: "inline-size",
        "[role=group] button": {
          whiteSpace: "normal",
          overflowWrap: "anywhere",
        },
        "@container (max-width: 376px)": {
          "[role=group] button": {
            px: 0.3,
            fontSize: 12.5,
            textWrap: "balance",
          },
          "[role=group] svg": { display: "none" },
        },
      }}
    >
      <Typography variant="subtitle1" fontWeight={600} sx={{ mb: 1 }}>
        {title}
      </Typography>
      <EndpointChoices
        title={title}
        choices={choices.map((c) => ({
          ...c,
          selected: c.next === side.kind,
          disabled: disabled || bound,
        }))}
        onChange={(kind) => change({ ...side, kind })}
      />
      <Stack spacing={2.25}>
        {side.kind === "URL" ? (
          bound ? (
            <TextField
              {...fieldProps}
              label={t("URL 清单")}
              value={t("URL 清单（{count} 条）", { count: count ?? 0 })}
            />
          ) : (
            <URLFields
              comparison
              value={urls}
              onChange={(text) => setURLs?.(text)}
            />
          )
        ) : local ? (
          <TextField
            {...fieldProps}
            required
            label={source ? t("源目录") : t("目标目录")}
            placeholder={t("执行节点上的绝对路径")}
            value={side.root}
            onChange={(e) => change({ ...side, root: e.target.value })}
          />
        ) : (
          <TextField
            {...fieldProps}
            required
            label={source ? t("源存储桶") : t("目标存储桶")}
            placeholder={t("连接名称/存储桶")}
            value={side.bucket}
            onChange={(e) => change({ ...side, bucket: e.target.value })}
          />
        )}
        <TextField
          {...fieldProps}
          required={single}
          label={inputLabel}
          value={side[field]}
          slotProps={{
            ...fieldProps.slotProps,
            formHelperText: { sx: { color: "warning.main" } },
          }}
          helperText={keyHint(side[field])}
          onChange={(e) => change({ ...side, [field]: e.target.value })}
        />
      </Stack>
    </Box>
  );
}

function modeWarning(mode: string) {
  switch (mode) {
    case "size-only":
      return t("大小相同的文件，内容也可能不同。");
    case "content":
      return t("SHA-256 会读取两端内容，可能产生流量费用。");
    default:
      return t("元数据一致不代表内容一致。");
  }
}

function methodDetail(mode: string) {
  if (mode === "content")
    return t(
      "完整读取两端对象流并计算 SHA-256，不保存对象文件到本地磁盘。会产生读取流量；大对象需要更多时间。",
    );
  if (mode === "size-only")
    return t("按相对路径和字节数比对。需要确认内容时请选择 SHA-256。");
  return t(
    "比较大小、Content-Type、Content-Encoding、Content-Disposition、Cache-Control 和自定义元数据，不读取对象内容。元数据一致不代表内容一致：两端 ETag 都是普通 MD5 形式且不同时，结果标为“ETag 不同”。需要确认内容时使用内容 SHA-256 模式。",
  );
}
const pair = {
  display: "grid",
  gridTemplateColumns: { xs: "minmax(0,1fr)", md: "repeat(2,minmax(0,1fr))" },
  gap: { xs: 2.25, md: 2.5 },
  alignItems: "start",
};

export function ComparisonForm({
  onStarted,
  onChanged,
  reloadToken,
}: {
  reloadToken: number;
  onStarted: (id: string) => void;
  onChanged: () => void;
}) {
  useI18n();
  const [params] = useSearchParams();
  const taskParam = params.get("comparisonTask");
  const taskId = Number(taskParam);
  const bound = taskParam !== null;
  const scope = useApi<{ data: TaskScope }>(
    bound && Number.isSafeInteger(taskId) && taskId > 0
      ? "/api/master/tasks/" + taskId + "/comparison-scope"
      : null,
  );
  const inherited = scope.data?.data;
  const [source, setSource] = useState(() => initialSide(params, "source"));
  const [dest, setDest] = useState(() => initialSide(params, "dest"));
  const [range, setRange] = useState(
    params.has("sourceKey") ? "object" : "prefix",
  );
  const [choice, setChoice] = useState("");
  const [node, setNode] = useState("");
  const [urls, setURLs] = useState("");
  const [oneWay, setOneWay] = useState<boolean | undefined>();
  const [checkers, setCheckers] = useState("");
  const [criteria, setCriteria] = useState<Criterion[]>([]);
  const [expanded, setExpanded] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const local = bound
    ? inherited?.source?.kind === "LOCAL" ||
      inherited?.destination?.kind === "LOCAL"
    : source.kind === "LOCAL" || dest.kind === "LOCAL";
  const registry = useApi<{ data: NodeRegistry }>(
    local || inherited?.group?.targets.some((t) => !t.bucket)
      ? "/api/master/nodes"
      : null,
    10000,
  );
  if (bound) {
    if (scope.loading && !inherited) return <LinearProgress />;
    if (
      scope.error ||
      !inherited ||
      !inherited.selection ||
      (inherited.group
        ? !inherited.group.targets.some((row) => row.taskId === taskId) ||
          inherited.group.targets[0]?.taskId !== inherited.selection.taskId
        : inherited.selection.taskId !== taskId) ||
      (!inherited.sourceBucket &&
        !["LOCAL", "URL"].includes(inherited.source?.kind || "")) ||
      (!inherited.destBucket && inherited.destination?.kind !== "LOCAL") ||
      !["prefix", "object"].includes(inherited.scope) ||
      (local && !inherited.nodes?.length)
    )
      return (
        <Alert severity="error">{scope.error || t("无法读取任务配置。")}</Alert>
      );
  }
  const available = (registry.data?.data?.nodes ?? []).filter(
    (n) => n.agent !== false && (!n.master || n.agent),
  );
  if (inherited?.group) {
    return (
      <ComparisonTargets
        plan={inherited.group}
        reloadToken={reloadToken}
        taskId={inherited.selection.taskId}
        focused={taskId !== inherited.selection.taskId ? taskId : undefined}
        source={inherited.sourceBucket}
        prefix={inherited.sourcePrefix}
        destinationPrefix={inherited.destPrefix}
        members={available}
        onSelect={onStarted}
        onChanged={onChanged}
        refreshScope={() => {
          void scope.refresh();
          void registry.refresh();
        }}
        risk={modeWarning}
      >
        <ComparisonSelection value={inherited.selection} compact />
      </ComparisonTargets>
    );
  }
  const options = bound
    ? boundOptions(inherited?.nodes, available)
    : available.map((n) => ({
        value: n.id || n.address,
        label: nodeName(n),
        offline: !n.online,
      }));
  const selected = local
    ? node ||
      (bound
        ? preferredNode(
            options,
            inherited?.sharedDirectory,
            inherited?.selection.sharedUnchecked,
          )
        : "")
    : "";
  const binding = inherited?.nodes?.find((n) => n.id === selected);
  const active = options.some((n) => n.value === selected && !n.offline);
  const single = (inherited?.scope ?? range) === "object";
  const side = (
    ep: Endpoint | undefined,
    bucket: string,
    prefix: string,
  ): Side => ({
    kind: ep?.kind ?? "S3",
    root: binding?.root ?? "",
    bucket,
    prefix,
    key: prefix,
  });
  const src = inherited
    ? side(inherited.source, inherited.sourceBucket, inherited.sourcePrefix)
    : source;
  const dst = inherited
    ? side(inherited.destination, inherited.destBucket, inherited.destPrefix)
    : dest;
  const buckets = src.kind === "S3" && dst.kind === "S3";
  const mode =
    choice === "content"
      ? "content"
      : !buckets || choice === "size-only"
        ? "size-only"
        : "metadata";
  const ignoreExtras = !single && (oneWay ?? src.kind === "URL");
  const moreLabel =
    checkers || (!bound && criteria.length)
      ? [
          checkers ? t("并发 {count}", { count: checkers }) : "",
          !bound && criteria.length
            ? t("{count} 条筛选条件", { count: criteria.length })
            : "",
        ]
          .filter(Boolean)
          .join(" · ")
      : "";

  async function start(event: FormEvent) {
    event.preventDefault();
    if (submitting) return;
    setSubmitting(true);
    setError("");
    try {
      const count = Number(checkers);
      if (
        checkers !== "" &&
        (!Number.isInteger(count) || count < 1 || count > 64)
      ) {
        setExpanded(true);
        throw new Error(t("并发数须为 1 至 64 的整数。"));
      }
      if (local && !active) throw new Error(t("请选择在线的执行节点。"));
      const settings = {
        mode,
        ...(selected ? { node: selected } : {}),
        ...(ignoreExtras ? { oneWay: true } : {}),
        ...(checkers ? { checkers: count } : {}),
      };
      let body;
      if (inherited) {
        body = { taskId, ...settings };
      } else {
        let selection;
        try {
          selection = criteriaPayload(criteria);
        } catch (e) {
          setExpanded(true);
          throw e;
        }
        body = {
          ...settings,
          ...selection,
          scope: range,
          sourcePrefix: single ? src.key : src.prefix,
          destPrefix: single ? dst.key : dst.prefix,
          ...(src.kind === "S3"
            ? { sourceBucket: src.bucket.trim() }
            : {
                sourceEndpoint:
                  src.kind === "LOCAL"
                    ? { type: "LOCAL", localPath: src.root }
                    : { type: "URL", urls: parseURLs(urls) },
              }),
          ...(dst.kind === "S3"
            ? { destBucket: dst.bucket.trim() }
            : { destinationEndpoint: { type: "LOCAL", localPath: dst.root } }),
        };
      }
      const result = await api<{ id: string }>("/api/master/comparisons", {
        method: "POST",
        body,
      });
      onStarted(result.id);
    } catch (e) {
      if (e instanceof ApiError && typeof e.response?.id === "string")
        onStarted(e.response.id);
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(false);
    }
  }
  return (
    <Paper
      variant="outlined"
      component="form"
      onSubmit={start}
      sx={{ p: { xs: 2, md: 3 }, minWidth: 0 }}
    >
      <Stack spacing={2.5}>
        <Box sx={pair}>
          <SelectField
            fullWidth
            label={t("比对范围")}
            value={single ? "object" : "prefix"}
            disabled={submitting || bound}
            onChange={(e) => setRange(e.target.value)}
          >
            <MenuItem value="prefix">
              {buckets ? t("存储桶 / 前缀") : t("目录 / 前缀")}
            </MenuItem>
            <MenuItem value="object">{t("单个对象")}</MenuItem>
          </SelectField>
          <SelectField
            fullWidth
            label={t("比对方式")}
            value={mode}
            disabled={submitting}
            onChange={(e) => setChoice(e.target.value)}
          >
            <MenuItem value="size-only">{t("仅比较大小")}</MenuItem>
            <MenuItem value="metadata" disabled={!buckets}>
              {t("元数据（不读取内容）")}
            </MenuItem>
            <MenuItem value="content">{t("内容 SHA-256（流式）")}</MenuItem>
          </SelectField>
        </Box>
        <Box sx={pair}>
          <SideFields
            source
            side={src}
            change={setSource}
            single={single}
            bound={bound}
            disabled={submitting}
            urls={urls}
            setURLs={setURLs}
            count={inherited?.sourceUrlCount}
          />
          <SideFields
            side={dst}
            change={setDest}
            single={single}
            bound={bound}
            disabled={submitting}
          />
        </Box>
        {(local || !single) && (
          <Box sx={{ ...pair, alignItems: "center" }}>
            {local && (
              <SelectField
                required
                fullWidth
                label={t("执行节点")}
                value={
                  options.some((o) => o.value === selected) ? selected : ""
                }
                onChange={(e) => setNode(e.target.value)}
                disabled={submitting}
                error={!!registry.error}
                helperText={
                  registry.error ||
                  (!registry.loading && !options.some((o) => !o.offline)
                    ? t("暂无在线执行节点。")
                    : undefined)
                }
              >
                {options.map((o) => (
                  <MenuItem key={o.value} value={o.value} disabled={o.offline}>
                    {o.label}
                    {o.offline ? " · " + t("离线") : ""}
                  </MenuItem>
                ))}
              </SelectField>
            )}
            {!single && (
              <Box sx={{ display: "flex", alignItems: "center", minWidth: 0 }}>
                <FormControlLabel
                  sx={{ mr: 0 }}
                  control={
                    <Checkbox
                      checked={ignoreExtras}
                      disabled={submitting}
                      onChange={(e) => setOneWay(e.target.checked)}
                    />
                  }
                  label={t("忽略目标端多出的对象")}
                />
                <Tooltip
                  arrow
                  title={t("只检查源端对象，不报告仅存在于目标端的对象。")}
                >
                  <IconButton size="small" aria-label={t("单向比对说明")}>
                    <InfoOutlined fontSize="small" />
                  </IconButton>
                </Tooltip>
              </Box>
            )}
          </Box>
        )}
        {inherited && (
          <ComparisonSelection
            value={inherited.selection}
            shared={inherited.sharedDirectory}
          />
        )}
        <Alert
          severity="warning"
          sx={{
            alignItems: "center",
            py: 0.15,
            "& .MuiAlert-action": { pt: 0 },
          }}
          action={
            <Tooltip arrow disableInteractive title={methodDetail(mode)}>
              <IconButton
                color="inherit"
                size="small"
                aria-label={t("比对说明")}
              >
                <InfoOutlined fontSize="small" />
              </IconButton>
            </Tooltip>
          }
        >
          {modeWarning(mode)}
        </Alert>
        {error && <Alert severity="error">{error}</Alert>}
        <Stack
          direction="row"
          flexWrap="wrap"
          justifyContent="space-between"
          alignItems="center"
          gap={1}
        >
          <Button
            size="small"
            sx={{ px: 0.75 }}
            aria-expanded={expanded}
            aria-controls={expanded ? "compare-options" : undefined}
            onClick={() => setExpanded(!expanded)}
            startIcon={
              expanded ? <ArrowDropDownRounded /> : <ArrowRightRounded />
            }
          >
            {t("更多选项")}
          </Button>
          {!expanded && moreLabel && (
            <Typography
              variant="body2"
              color="text.secondary"
              sx={{
                order: { xs: 3, sm: 0 },
                width: { xs: "100%", sm: "auto" },
              }}
            >
              {moreLabel}
            </Typography>
          )}
          {!expanded && (
            <Button
              type="submit"
              variant="contained"
              disabled={submitting || (local && !active)}
              sx={{ ml: "auto", px: { xs: 1.75, sm: 2.5 } }}
            >
              {t("开始比对")}
            </Button>
          )}
        </Stack>
        {expanded && (
          <Stack id="compare-options" spacing={2.25}>
            <TextField
              label={t("比对并发数")}
              value={checkers}
              placeholder={mode === "content" ? "8" : "32"}
              sx={{ maxWidth: 240 }}
              onChange={(e) => setCheckers(e.target.value)}
              disabled={submitting}
              type="number"
              slotProps={{
                htmlInput: { min: 1, max: 64, step: 1 },
                inputLabel: { shrink: true },
              }}
            />
            {!bound && (
              <TransferCriteria rows={criteria} onChange={setCriteria} />
            )}
            <Button
              type="submit"
              variant="contained"
              disabled={submitting || (local && !active)}
              sx={{ alignSelf: "end" }}
            >
              {t("开始比对")}
            </Button>
          </Stack>
        )}
      </Stack>
    </Paper>
  );
}
