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

export interface IdentifiedExecutionGroup extends ExecutionGroup { key: number; positions: readonly number[] }

// A page may extend either end of a tool group. Keep its existing DOM identity
// through shared entries, including the uncontrolled nested details and focus.
export function identifiedExecutionGroups(entries: readonly Entry[], previous: readonly IdentifiedExecutionGroup[]): IdentifiedExecutionGroup[] {
  const owners = new Map<number, number>();
  for (const g of previous) if (g.tools) for (const pos of g.positions) owners.set(pos, g.key);
  let nextKey = Math.max(-1, ...previous.map(g => g.key)) + 1;
  const used = new Set<number>();
  return executionGroups(entries).map(g => {
    const positions = entries.slice(g.start, g.end).map(e => e.pos);
    const prior = g.tools ? positions.map(pos => owners.get(pos)).find(key => key !== undefined && !used.has(key)) : undefined;
    const key = prior ?? nextKey++;
    used.add(key);
    return { ...g, key, positions };
  });
}
