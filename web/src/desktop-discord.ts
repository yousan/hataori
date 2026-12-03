export interface DiscordState {
  status: "idle" | "opening" | "pending" | "verified" | "consenting" | "confirming" | "saved" | "refused";
  nonce?: string;
  challenge?: string;
  account?: { id: string; name: string } | null;
}
export type DiscordRequest = { action: "status" } | { action: "begin"; token: string; channel: string } | { action: "cancel" | "confirm"; nonce: string };

// A late mount read cannot replace a newer explicit connection/cancellation.
export class DiscordViewRead {
  private generation = 0;
  invalidate() { this.generation++; }
  async load(read: () => Promise<DiscordState>, apply: (state: DiscordState) => void) {
    const generation = this.generation;
    try { const state = await read(); if (generation === this.generation) apply(state); }
    catch (error) { if (generation === this.generation) throw error; }
  }
}
export async function discordRequest(request: DiscordRequest): Promise<DiscordState> {
  if (location.origin !== "hataori-desktop://instance" || !window.hataoriNative?.discord) throw new Error("Native connection unavailable");
  const result = await window.hataoriNative.discord(request) as DiscordState;
  if (!result || !["idle", "opening", "pending", "verified", "consenting", "confirming", "saved", "refused"].includes(result.status) || result.nonce !== undefined && !/^[0-9a-f]{32}$/u.test(result.nonce) || result.account && (typeof result.account.name !== "string" || typeof result.account.id !== "string" || !/^[1-9][0-9]{0,19}$/u.test(result.account.id))) throw new Error("Invalid connection reply");
  return result;
}
