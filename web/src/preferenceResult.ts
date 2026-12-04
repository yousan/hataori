// Browser appearance is already shared in this browser. Only report persistence
// after reading back the real preference; a blocked store is page-only success.
export function preferenceResult(key: string, expected: string): "kept" | "pageOnly" {
  try { return localStorage.getItem(key) === expected ? "kept" : "pageOnly"; }
  catch { return "pageOnly"; }
}
