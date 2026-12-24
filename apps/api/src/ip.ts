const toInt = (ip: string) => ip.split('.').reduce((n, part) => n * 256 + Number(part), 0);
const toIp = (n: number) => [24, 16, 8, 0].map((shift) => Math.floor(n / 2 ** shift) % 256).join('.');

/** Normalises an IPv4 prefix between /8 and /30, or returns undefined. */
export function parseCidr(input: string): string | undefined {
  const match = /^(\d{1,3}(?:\.\d{1,3}){3})\/(\d{1,2})$/.exec(input.trim());
  if (!match) return;
  const [ip, bits] = [match[1]!, Number(match[2])];
  if (bits < 8 || bits > 30 || ip.split('.').some((part) => Number(part) > 255)) return;
  const size = 2 ** (32 - bits);
  return `${toIp(Math.floor(toInt(ip) / size) * size)}/${bits}`;
}

/** Lowest unused host address, skipping the network and broadcast addresses. */
export function freeIp(cidr: string, used: Iterable<string>): string | undefined {
  const [base, bits] = cidr.split('/') as [string, string];
  const taken = new Set(used);
  const start = toInt(base);
  const broadcast = start + 2 ** (32 - Number(bits)) - 1;
  for (let n = start + 1; n < broadcast; n++) {
    if (!taken.has(toIp(n))) return toIp(n);
  }
}
