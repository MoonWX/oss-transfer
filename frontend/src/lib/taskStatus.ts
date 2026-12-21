export type RecoverySummary = {
  status:
    "RECOVERING" | "RECOVERED" | "RECOVERY_REVIEW" | "RECOVERY_INCOMPLETE";
  taskIds: number[];
  total: number;
  written: number;
  skipped: number;
};

type TaskOutcome = { status: string; recoverySummary?: RecoverySummary };

// Leave the actual lifecycle and destination-specific transfer ledger intact.
export const displayStatus = (task: TaskOutcome) =>
  task.recoverySummary?.status ?? task.status;
export const outstandingFailures = (
  task: TaskOutcome & { failedObjectCount?: number },
) => {
  const original = Number(task.failedObjectCount || 0);
  const summary = task.recoverySummary;
  return summary
    ? Math.max(0, Math.min(original, summary.total - summary.written))
    : original;
};

// The parent lifecycle is separate from scanning and child queue states.
export const parentTaskStates = [
  "RUNNING",
  "STOPPING",
  "RESUMING",
  "COMPLETED",
  "PARTIAL_FAILED",
  "FAILED",
  "STOPPED",
];

export function taskStatusGroup(status: string) {
  if (status === "LIST_DONE") return "RUNNING";
  if (status === "PENDING") return "WAITING";
  return status;
}

export function parentTaskFilterStates(tasks: TaskOutcome[], selected = "") {
  const present = new Set(
    tasks.map((task) => taskStatusGroup(displayStatus(task))),
  );
  // Keep a selected compatibility filter stable across polling and history pages.
  if (selected) present.add(selected);
  return [
    ...parentTaskStates,
    ...[
      "RECOVERING",
      "RECOVERED",
      "RECOVERY_REVIEW",
      "RECOVERY_INCOMPLETE",
      "WAITING",
      "RECOVERABLE",
    ].filter((state) => present.has(state)),
  ];
}
