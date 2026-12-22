import { useSyncExternalStore } from "react";

export const decimal = {
  base: 1000,
  labels: ["B", "KB", "MB", "GB", "TB", "PB", "EB"],
} as const;
export const binary = {
  base: 1024,
  labels: ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"],
} as const;
export type ByteUnits = typeof decimal | typeof binary;

// Use the same thresholds for amounts, rates and chart axes. Logarithms
// round down at some exact powers of 1000.
export function byteOrder(bytes: number, units: ByteUnits) {
  let order = 0;
  while (order < units.labels.length - 1 && bytes >= units.base ** (order + 1))
    order++;
  return order;
}

const storageKey = "oss-transfer-byte-units";
function readPreference(): ByteUnits {
  if (typeof window === "undefined") return decimal;
  try {
    return localStorage.getItem(storageKey) === "binary" ? binary : decimal;
  } catch {
    return decimal;
  }
}

let current = readPreference();
export const getByteUnits = () => current;
const listeners = new Set<() => void>();
function apply(units: ByteUnits) {
  if (current === units) return;
  current = units;
  listeners.forEach((listener) => listener());
}

export function setByteUnits(units: ByteUnits) {
  try {
    localStorage.setItem(storageKey, units === binary ? "binary" : "decimal");
  } catch {
    // The setting still works for this tab without persistent storage.
  }
  apply(units);
}

if (typeof window !== "undefined")
  window.addEventListener("storage", (event) => {
    if (event.key === storageKey || event.key === null) apply(readPreference());
  });

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export const useByteUnits = () => useSyncExternalStore(subscribe, getByteUnits);
