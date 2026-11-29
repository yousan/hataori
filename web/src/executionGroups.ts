import type { Entry } from "./conversation";

export interface ExecutionGroup { start: number; end: number; pos: number; tools: boolean }
// Group only adjacent recorded tool entries. Text, requests, answers, turn
// boundaries and failures remain visible in their original order.
export function executionGroups(entries: readonly Entry[]): ExecutionGroup[] {
  const groups: ExecutionGroup[] = [];
  for (let i = 0; i < entries.length; i++) {
    const tools = entries[i].kind === "tool";
    const last = groups.at(-1);
    if (tools && last?.tools) last.end = i + 1;
    else groups.push({ start: i, end: i + 1, pos: entries[i].pos, tools });
  }
  return groups;
}
