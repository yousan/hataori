// A navigation hint only: the server still decides which threads may be read.
export function linkedThread(search: string): number | null {
  const value = new URLSearchParams(search).get("thread");
  if (value === null || !/^[1-9][0-9]*$/.test(value)) return null;
  const id = Number(value);
  return Number.isSafeInteger(id) ? id : null;
}
