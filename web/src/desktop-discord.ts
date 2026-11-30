export interface DiscordState {
  status: "idle" | "opening" | "pending" | "verified" | "consenting" | "confirming" | "saved" | "refused";
  nonce?: string;
  challenge?: string;
  account?: { id: string; name: string } | null;
}
export type DiscordRequest = { action: "status" } | { action: "begin"; token: string; channel: string } | { action: "cancel" | "confirm"; nonce: string };
export async function discordRequest(request: DiscordRequest): Promise<DiscordState> {
  if (location.origin !== "hataori-desktop://instance" || !window.hataoriNative?.discord) throw new Error("Native connection unavailable");
  const result = await window.hataoriNative.discord(request) as DiscordState;
  if (!result || !["idle", "opening", "pending", "verified", "consenting", "confirming", "saved", "refused"].includes(result.status) || result.nonce !== undefined && !/^[0-9a-f]{32}$/u.test(result.nonce) || result.account && (typeof result.account.name !== "string" || typeof result.account.id !== "string" || !/^[1-9][0-9]{0,19}$/u.test(result.account.id))) throw new Error("Invalid connection reply");
  return result;
}
