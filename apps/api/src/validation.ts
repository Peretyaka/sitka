import { z } from 'zod';

export const wireguardKey = z.string().refine((key) => {
  const raw = Buffer.from(key, 'base64');
  return raw.length === 32 && raw.toString('base64') === key;
}, 'must be a WireGuard public key');
