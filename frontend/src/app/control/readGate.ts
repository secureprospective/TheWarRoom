// A gate on how many league reads this tab has open at once. Home reads ~10 things for every league
// together, so 14 leagues sent ~140 reads in one second; the server holds 64 and refused the rest as
// busy (1,622 refusals in a 22-minute Lab soak, 12-01). Reads past the limit wait their turn here.
// Changes never wait: a commissioner's pause must not queue behind a page of tiles.
export const READ_LIMIT = 12;

export function createReadGate(limit = READ_LIMIT) {
  let open = 0;
  const waiting: (() => void)[] = [];
  const release = () => {
    open--;
    const next = waiting.shift();
    if (next) { open++; next(); }
  };
  return async function gated<T>(run: () => Promise<T>): Promise<T> {
    if (open < limit) open++;
    else await new Promise<void>(resolve => waiting.push(resolve));
    try { return await run(); } finally { release(); }
  };
}
