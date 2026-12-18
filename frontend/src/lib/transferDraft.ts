import { newQueue, safeQueue, type QueueBinding } from "./queues";
import { isProvider, draftPattern, type Provider } from "./callback";
import { isConflictPolicy, type ConflictPolicy } from "./conflictPolicy";
import {
  mappingModes,
  type OssKeyMapping,
  type OssKeyMappingMode,
} from "./ossKeyMapping";
import {
  timeRule,
  parseURLs,
  publicURL,
  validCriteria,
  type Criterion,
  type URLItem,
  type ObjectRule,
} from "./transferCriteria";
import type { RequestLimits } from "./taskRequestLimits";
export const isLocalDirection = (dir: string) =>
  dir === "OSS_TO_LOCAL" || dir === "LOCAL_TO_OSS";
export type Direction =
  "OSS_TO_OSS" | "OSS_TO_LOCAL" | "LOCAL_TO_OSS" | "URL_TO_OSS";

export type Binding = { executionNodeIp: string; localPath: string };
export type TransferForm = {
  direction: Direction;
  sourceAlias: string;
  sourceBucket: string;
  destinationAlias: string;
  destinationBucket: string;
  sourceMode: "all" | "prefix" | "object";
  sourceSelection: string;
  destinationMode: "original" | "object" | "prefix";
  destinationKey: string;
  ossMappingMode: OssKeyMappingMode;
  ossTargetPrefix: string;
  ossTargetKey: string;
  bindings: Binding[];
  eligibleWorkerNodes: string[] | null;
  conflictPolicy: ConflictPolicy;
  // Switching back, including by selecting a URL or local source, must
  // restore the previous one-time choice. Never include it in the payload.
  onceConflictPolicy?: ConflictPolicy;
  distributionMode: "affinity" | "balanced";
  rangedDownload: RangedDownload;
  // Only for several bound nodes, and only after the confirmation dialog.
  skipSharedCheck: boolean;
  criteria: Criterion[];
  urls: string;
  mode: "once" | "sync";
  reconcileMinutes: string;
  // Keep only public identifiers. A copied task always starts unbound.
  queue?: QueueBinding;
  callbackProvider?: Provider;
  callbackDraftId?: string;
  callbackRuleId?: string;
  taskBandwidthLimitMbps: string;
  listQps: string;
  headQps: string;
  putQps: string;
};
// Only downloads into a local directory can turn ranged downloads off.
export type RangedDownload = "auto" | "off";
export type Draft = {
  version: 1;
  form: TransferForm;
  tab: number;
  batchKind: "buckets" | "tasks" | "local";
  batchFormat: "json" | "csv";
  batchText: string;
  pendingRequest?: { id: string; fingerprint: string };
  // Set when reading: a submission that skipped the shared check may already
  // have been accepted, and the restored form no longer skips it.
  skippedSubmission?: boolean;
};

export const DRAFT_KEY = "oss-transfer-create-draft";
export const freshForm = (): TransferForm => ({
  direction: "OSS_TO_OSS",
  sourceAlias: "",
  sourceBucket: "",
  destinationAlias: "",
  destinationBucket: "",
  sourceMode: "all",
  sourceSelection: "",
  destinationMode: "original",
  destinationKey: "",
  ossMappingMode: "PRESERVE",
  ossTargetPrefix: "",
  ossTargetKey: "",
  bindings: [{ executionNodeIp: "", localPath: "" }],
  eligibleWorkerNodes: null,
  conflictPolicy: "SKIP",
  distributionMode: "balanced",
  rangedDownload: "auto",
  skipSharedCheck: false,
  criteria: [],
  urls: "",
  mode: "once",
  reconcileMinutes: "1440",
  taskBandwidthLimitMbps: "",
  listQps: "",
  headQps: "",
  putQps: "",
});

export function cleanMappingFields(form: TransferForm): TransferForm {
  const next = { ...form };
  if (next.direction === "URL_TO_OSS") {
    next.sourceMode = "all";
    next.sourceSelection = "";
  }
  if (next.direction === "LOCAL_TO_OSS" || next.direction === "URL_TO_OSS")
    next.mode = "once";
  if (next.mode !== "sync") delete next.queue;
  if (next.mode !== "sync" || !isProvider(next.callbackProvider)) {
    delete next.callbackProvider;
    delete next.callbackDraftId;
    delete next.callbackRuleId;
  } else if (next.callbackProvider !== "jdcloud") {
    delete next.callbackRuleId;
  }
  if (next.mode === "once" && next.onceConflictPolicy !== undefined) {
    next.conflictPolicy = next.onceConflictPolicy;
    delete next.onceConflictPolicy;
  }
  if (
    next.direction === "LOCAL_TO_OSS" ||
    !mappingModes(next.sourceMode).includes(next.ossMappingMode)
  )
    next.ossMappingMode = "PRESERVE";
  if (!["ADD_PREFIX", "REPLACE_PREFIX"].includes(next.ossMappingMode))
    next.ossTargetPrefix = "";
  if (next.ossMappingMode !== "EXACT_KEY") next.ossTargetKey = "";
  if (next.sourceMode === "all") next.sourceSelection = "";
  // A hidden choice must not come back when the user returns to a download.
  if (next.direction !== "OSS_TO_LOCAL") next.rangedDownload = "auto";
  // A skipped check must not silently return when nodes are added again.
  if (!isLocalDirection(next.direction) || next.bindings.length < 2)
    next.skipSharedCheck = false;
  return next;
}

// A signed link or user information pasted by mistake must not survive
// a reload. Keep the rest of the unfinished form editable.
export function storedForm(form: TransferForm) {
  if (form.queue !== undefined && !safeQueue(form.queue))
    form = { ...form, queue: newQueue() };
  if (form.urls) {
    try {
      parseURLs(form.urls);
    } catch {
      return { ...form, urls: "" };
    }
  }
  return form;
}

// Apply to both the editor and the serialized idempotency payload. Parsing
// also catches JSON-escaped keys, user info and query delimiters. An unsafe
// batch is never restored as a partial set of tasks.
function safeURLFields(text: string): boolean {
  if (!/https?:|"urls?"|\\u/i.test(text)) return true;
  try {
    let safe = true;
    JSON.parse(text, (key: string, value: unknown) => {
      if (
        (key.toLowerCase() === "url" ||
          (typeof value === "string" && /^\s*https?:\/\//i.test(value))) &&
        !publicURL(value)
      )
        safe = false;
      return value;
    });
    return safe;
  } catch {
    // An incomplete URL list cannot be inspected reliably while typing.
    return false;
  }
}

function forStorage(draft: Draft): Draft {
  return {
    ...draft,
    form: storedForm(draft.form),
    batchText: safeURLFields(draft.batchText) ? draft.batchText : "",
    pendingRequest:
      draft.pendingRequest && safeURLFields(draft.pendingRequest.fingerprint)
        ? draft.pendingRequest
        : undefined,
  };
}

export function saveDraft(storageKey: string, draft: Draft) {
  try {
    sessionStorage.setItem(storageKey, JSON.stringify(forStorage(draft)));
  } catch {
    // The in-memory identity still protects retries in this page.
  }
}

export function readDraft(storageKey: string): Draft | null {
  try {
    const saved = sessionStorage.getItem(storageKey);
    if (!saved) return null;
    const draft = JSON.parse(saved) as Draft;
    if (
      draft.version !== 1 ||
      !draft.form ||
      ![0, 1].includes(draft.tab) ||
      !["buckets", "tasks", "local"].includes(draft.batchKind) ||
      !["json", "csv"].includes(draft.batchFormat) ||
      typeof draft.batchText !== "string"
    )
      return null;
    const baseline = freshForm();
    const { dateAfter, dateBefore, targetRelativePath, ...current } =
      draft.form as TransferForm & {
        targetRelativePath?: string;
        dateAfter?: string;
        dateBefore?: string;
      };
    const form = { ...baseline, ...current };
    if (
      form.direction === "OSS_TO_LOCAL" &&
      form.sourceMode === "object" &&
      typeof targetRelativePath === "string" &&
      targetRelativePath.trim() &&
      form.ossMappingMode === "PRESERVE"
    ) {
      form.ossMappingMode = "EXACT_KEY";
      form.ossTargetKey = targetRelativePath.trim();
    }
    if (!current.criteria) {
      if (dateAfter) form.criteria.push(timeRule("AFTER", dateAfter));
      if (dateBefore) form.criteria.push(timeRule("BEFORE", dateBefore));
    }
    delete (form as TransferForm & { storageId?: unknown }).storageId;
    if (
      !validCriteria(form.criteria) ||
      (form.queue !== undefined && !safeQueue(form.queue)) ||
      (form.callbackProvider !== undefined &&
        !isProvider(form.callbackProvider)) ||
      (form.callbackRuleId !== undefined &&
        typeof form.callbackRuleId !== "string") ||
      (form.callbackDraftId !== undefined &&
        (!form.callbackProvider || !draftPattern.test(form.callbackDraftId))) ||
      !["once", "sync"].includes(form.mode) ||
      !["OSS_TO_OSS", "OSS_TO_LOCAL", "LOCAL_TO_OSS", "URL_TO_OSS"].includes(
        form.direction,
      ) ||
      !["all", "prefix", "object"].includes(form.sourceMode) ||
      !["original", "object", "prefix"].includes(form.destinationMode) ||
      !["PRESERVE", "ADD_PREFIX", "REPLACE_PREFIX", "EXACT_KEY"].includes(
        form.ossMappingMode,
      ) ||
      !isConflictPolicy(form.conflictPolicy) ||
      (form.onceConflictPolicy !== undefined &&
        (form.mode !== "sync" || !isConflictPolicy(form.onceConflictPolicy))) ||
      !["affinity", "balanced"].includes(form.distributionMode) ||
      !["auto", "off"].includes(form.rangedDownload) ||
      !Array.isArray(form.bindings) ||
      form.bindings.length === 0 ||
      form.bindings.some(
        (binding) =>
          typeof binding?.executionNodeIp !== "string" ||
          typeof binding?.localPath !== "string",
      ) ||
      (form.eligibleWorkerNodes !== null &&
        (!Array.isArray(form.eligibleWorkerNodes) ||
          form.eligibleWorkerNodes.some((node) => typeof node !== "string"))) ||
      Object.keys(baseline).some(
        (key) =>
          key !== "criteria" &&
          key !== "bindings" &&
          key !== "eligibleWorkerNodes" &&
          key !== "skipSharedCheck" &&
          typeof form[key as keyof TransferForm] !== "string",
      )
    )
      return null;
    if (
      draft.pendingRequest &&
      (!/^[a-f0-9]{32}$/.test(draft.pendingRequest.id) ||
        typeof draft.pendingRequest.fingerprint !== "string")
    )
      delete draft.pendingRequest;
    // Older builds saved raw JSON and a second copy in the retry identity.
    const safe = forStorage({ ...draft, form });
    if (
      safe.batchText !== draft.batchText ||
      safe.pendingRequest !== draft.pendingRequest ||
      safe.form !== form
    ) {
      clearSavedDraft(storageKey);
      saveDraft(storageKey, safe);
    }
    // Skipping the shared check needs a fresh confirmation, never a draft.
    const skippedSubmission =
      draft.tab === 0 &&
      form.skipSharedCheck === true &&
      Boolean(safe.pendingRequest);
    safe.form.skipSharedCheck = false;
    return { ...safe, form: cleanMappingFields(safe.form), skippedSubmission };
  } catch {
    return null;
  }
}

export function clearSavedDraft(storageKey: string) {
  try {
    sessionStorage.removeItem(storageKey);
  } catch {
    /* Draft storage may be unavailable in restricted browsers. */
  }
}

type TemplateEndpoint = {
  s3Alias?: string;
  bucket?: string;
  prefix?: string;
  objectKey?: string;
  nodeBindings?: Binding[];
  urls?: URLItem[];
};
export type TaskTemplate = {
  kind: Draft["batchKind"];
  request: {
    direction: Direction;
    sourceEndpoint?: TemplateEndpoint;
    destinationEndpoint?: TemplateEndpoint;
    sourceS3Alias?: string;
    sourceBucket?: string;
    destS3Alias?: string;
    destBucket?: string;
    prefix?: string;
    objectKey?: string;
    targetRelativePath?: string;
    keyMapping?: OssKeyMapping;
    eligibleWorkerNodes?: string[];
    filters?: ObjectRule[];
    dateAfter?: string;
    dateBefore?: string;
    sync?: { reconcileMinutes: number };
    conflictPolicy: ConflictPolicy;
    distributionMode: TransferForm["distributionMode"];
    rangedDownload?: RangedDownload;
    taskBandwidthLimitMbps?: number;
    requestLimits?: RequestLimits;
  };
};

// Read the template endpoint only. A status summary may omit the URL list,
// the complete node bindings or a date offset, so it cannot seed a safe copy.
export function copyDraft(template?: TaskTemplate): Draft | null {
  const r = template?.request;
  if (
    !template ||
    !r ||
    !isConflictPolicy(r.conflictPolicy) ||
    !validCriteria(r.filters ?? [])
  )
    return null;
  const draft: Draft = {
    version: 1,
    tab: 0,
    batchKind: template.kind,
    batchFormat: "json",
    batchText: "",
    form: freshForm(),
  };
  const limits = r.requestLimits;
  if (
    template.kind === "tasks" ||
    limits?.scope === "PER_NODE" ||
    limits?.bandwidthBitsPerSecond
  ) {
    // Fields with no matching form control must remain editable and intact.
    return { ...draft, tab: 1, batchText: JSON.stringify([r], null, 2) };
  }
  const src = r.sourceEndpoint,
    dst = r.destinationEndpoint;
  const local = isLocalDirection(r.direction);
  const bindings = (r.direction === "LOCAL_TO_OSS" ? src : dst)?.nodeBindings;
  if (local ? !bindings?.length : !r.eligibleWorkerNodes?.length) return null;
  const prefix = r.prefix ?? src?.prefix,
    objectKey = r.objectKey ?? src?.objectKey;
  const criteria: Criterion[] = [...(r.filters ?? [])];
  if (r.dateAfter) criteria.push(timeRule("AFTER", r.dateAfter));
  if (r.dateBefore) criteria.push(timeRule("BEFORE", r.dateBefore));
  const form: TransferForm = {
    ...freshForm(),
    direction: r.direction,
    criteria,
    sourceAlias: r.sourceS3Alias ?? src?.s3Alias ?? "",
    sourceBucket: r.sourceBucket ?? src?.bucket ?? "",
    sourceMode: objectKey ? "object" : prefix ? "prefix" : "all",
    sourceSelection: objectKey ?? prefix ?? "",
    destinationAlias: r.destS3Alias ?? dst?.s3Alias ?? "",
    destinationBucket: r.destBucket ?? dst?.bucket ?? "",
    destinationMode: dst?.objectKey
      ? "object"
      : dst?.prefix
        ? "prefix"
        : "original",
    destinationKey: dst?.objectKey ?? dst?.prefix ?? "",
    ossMappingMode:
      r.keyMapping?.mode ?? (r.targetRelativePath ? "EXACT_KEY" : "PRESERVE"),
    ossTargetPrefix: r.keyMapping?.targetPrefix ?? "",
    ossTargetKey: r.keyMapping?.targetKey ?? r.targetRelativePath ?? "",
    eligibleWorkerNodes: local ? null : (r.eligibleWorkerNodes ?? []),
    bindings: local
      ? bindings!.map(({ executionNodeIp, localPath }) => ({
          executionNodeIp,
          localPath,
        }))
      : freshForm().bindings,
    urls: src?.urls?.map((item) => item.url + "\t" + item.key).join("\n") ?? "",
    mode: r.sync ? "sync" : "once",
    reconcileMinutes: String(r.sync?.reconcileMinutes ?? 1440),
    rangedDownload: r.rangedDownload ?? "auto",
    distributionMode: r.distributionMode,
    conflictPolicy: r.conflictPolicy,
    listQps: String(limits?.listQps ?? ""),
    headQps: String(limits?.headQps ?? ""),
    putQps: String(limits?.putQps ?? ""),
    taskBandwidthLimitMbps: String(r.taskBandwidthLimitMbps ?? ""),
  };
  return { ...draft, form: cleanMappingFields(form) };
}
