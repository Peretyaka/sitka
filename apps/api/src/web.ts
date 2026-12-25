import { createHash } from 'node:crypto';
import { glob, readFile } from 'node:fs/promises';
import { join } from 'node:path';
import type { RequestHandler } from 'express';

/** Next puts inline scripts into static pages; only those exact scripts may run. */
async function inlineScripts(root: string) {
  const hashes = new Set<string>();
  for await (const file of glob('**/*.html', { cwd: root })) {
    const html = await readFile(join(root, file), 'utf8');
    for (const [, body] of html.matchAll(/<script(?![^>]*\ssrc=)[^>]*>([\s\S]*?)<\/script>/g)) {
      if (body) hashes.add(`'sha256-${createHash('sha256').update(body).digest('base64')}'`);
    }
  }
  return [...hashes];
}

export async function securityHeaders(root?: string): Promise<RequestHandler> {
  const headers = {
    'Content-Security-Policy': [
      "default-src 'self'", ["script-src 'self'", ...(root ? await inlineScripts(root) : [])].join(' '),
      "style-src 'self' 'unsafe-inline'", "img-src 'self' data:", "base-uri 'none'", "form-action 'self'", "frame-ancestors 'none'",
    ].join('; '),
    'Referrer-Policy': 'no-referrer',
    'X-Content-Type-Options': 'nosniff',
  };
  return (req, res, next) => {
    res.set(headers);
    if (req.path.startsWith('/v1/')) res.set('Cache-Control', 'no-store');
    next();
  };
}
