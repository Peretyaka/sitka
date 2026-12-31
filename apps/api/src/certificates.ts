import { createHash, createPrivateKey, createPublicKey, generateKeyPairSync, randomBytes, sign, X509Certificate, type KeyObject } from 'node:crypto';

/**
 * Certificates for sites in .sitka. Node can check certificates but not make them, and
 * what we need is small: this file only writes DER, it never parses what others send.
 */

const HOUR = 3600_000, DAY = 24 * HOUR;
const ROOT_DAYS = 3650;
/** Nodes ask for a new one every day, so this is how long the server may be down. */
const SITE_DAYS = 30;

function tlv(tag: number, ...parts: Buffer[]): Buffer {
  const value = Buffer.concat(parts);
  const size: number[] = [];
  for (let n = value.length; n > 0; n >>= 8) size.unshift(n & 255);
  return Buffer.concat([Buffer.from(value.length < 128 ? [tag, value.length] : [tag, 128 | size.length, ...size]), value]);
}
const seq = (...parts: Buffer[]) => tlv(0x30, ...parts);
const octets = (value: Buffer) => tlv(0x04, value);
const bits = (value: Buffer, unused = 0) => tlv(0x03, Buffer.from([unused]), value);
const TRUE = Buffer.from([0x01, 0x01, 0xff]);
/** A tag that a structure gives to one of its fields. */
const field = (n: number, ...parts: Buffer[]) => tlv(0xa0 | n, ...parts);
const plain = (n: number, value: Buffer) => tlv(0x80 | n, value);

function oid(text: string): Buffer {
  const [a, b, ...rest] = text.split('.').map(Number) as [number, number, ...number[]];
  return tlv(0x06, Buffer.from([a * 40 + b, ...rest.flatMap((n) => {
    const out = [n & 127];
    while ((n >>= 7) > 0) out.unshift(128 | (n & 127));
    return out;
  })]));
}
/** Two digits of a year mean 1950-2049; later ones need the longer form. */
const time = (at: Date) => {
  const text = `${at.toISOString().replace(/\D/g, '').slice(0, 14)}Z`;
  return at.getUTCFullYear() < 2050 ? tlv(0x17, Buffer.from(text.slice(2))) : tlv(0x18, Buffer.from(text));
};
const commonName = (name: string) => seq(tlv(0x31, seq(oid('2.5.4.3'), tlv(0x0c, Buffer.from(name)))));
const extension = (id: string, critical: boolean, value: Buffer) => seq(oid(id), ...(critical ? [TRUE] : []), octets(value));
const keyId = (key: KeyObject) => createHash('sha1').update(key.export({ type: 'spki', format: 'der' })).digest();

const ECDSA_SHA256 = seq(oid('1.2.840.10045.4.3.2'));
const SERVER_AUTH = extension('2.5.29.37', false, seq(oid('1.3.6.1.5.5.7.3.1')));

function certificate(subject: string, key: KeyObject, issuer: string, issuerKey: KeyObject, days: number, extensions: Buffer[]) {
  const [from, to] = [new Date(Date.now() - HOUR), new Date(Date.now() + days * DAY)]; // clocks differ
  const serial = randomBytes(16);
  serial[0] = (serial[0]! & 0x7f) | 0x40; // positive, and never starts with zeros
  const body = seq(
    field(0, tlv(0x02, Buffer.from([2]))), tlv(0x02, serial), ECDSA_SHA256, commonName(issuer), seq(time(from), time(to)), commonName(subject),
    key.export({ type: 'spki', format: 'der' }), field(3, seq(...extensions)),
  );
  const der = seq(body, ECDSA_SHA256, bits(sign('sha256', body, issuerKey)));
  const pem = `-----BEGIN CERTIFICATE-----\n${der.toString('base64').replace(/.{1,64}/g, '$&\n')}-----END CERTIFICATE-----\n`;
  return { pem, expires_at: to };
}

export interface Authority { name: string; private_key: Buffer }

/** The only top-level domain that our authorities vouch for. Clients check this too, see core/internal/daemon/trust.go. */
const DOMAIN = 'sitka';

export function newAuthority(organization: string) {
  const { publicKey, privateKey } = generateKeyPairSync('ec', { namedCurve: 'P-256' });
  // Two authorities must never have one name: programs look them up by it. At most 64 characters are allowed.
  const name = `Sitka ${[...organization.replace(/\p{C}/gu, '')].slice(0, 40).join('')} ${randomBytes(4).toString('hex')}`;
  const { pem, expires_at } = certificate(name, publicKey, name, privateKey, ROOT_DAYS, [
    extension('2.5.29.19', true, seq(TRUE, tlv(0x02, Buffer.from([0])))), // an authority that cannot make other ones
    extension('2.5.29.15', true, bits(Buffer.from([0x06]), 1)), // signs certificates and lists of revoked ones
    SERVER_AUTH, // not for mail or programs
    // Only names in .sitka. A kind of name that is not mentioned would be free, so all addresses are excluded.
    extension('2.5.29.30', true, seq(
      field(0, seq(plain(2, Buffer.from(DOMAIN)))),
      field(1, seq(plain(7, Buffer.alloc(8))), seq(plain(7, Buffer.alloc(32)))),
    )),
    extension('2.5.29.14', false, octets(keyId(publicKey))),
  ]);
  return { name, certificate: pem, private_key: privateKey.export({ type: 'pkcs8', format: 'der' }), expires_at };
}

/** Reads the public key of a node: base64 of SPKI. Undefined if it is not P-256. */
export function siteKey(input: string): KeyObject | undefined {
  try {
    const key = createPublicKey({ key: Buffer.from(input, 'base64'), format: 'der', type: 'spki' });
    return key.asymmetricKeyDetails?.namedCurve === 'prime256v1' ? key : undefined;
  } catch {
    return undefined;
  }
}

export function siteCertificate(authority: Authority, key: KeyObject, names: string[]) {
  const issuerKey = createPrivateKey({ key: authority.private_key, format: 'der', type: 'pkcs8' });
  return certificate('Sitka', key, authority.name, issuerKey, SITE_DAYS, [
    extension('2.5.29.19', true, seq()),
    extension('2.5.29.15', true, bits(Buffer.from([0x80]), 7)), // signs handshakes
    SERVER_AUTH,
    extension('2.5.29.17', false, seq(...names.map((name) => plain(2, Buffer.from(name))))),
    extension('2.5.29.35', false, seq(plain(0, keyId(createPublicKey(issuerKey))))),
    extension('2.5.29.14', false, octets(keyId(key))),
  ]);
}

export const fingerprint = (pem: string) => new X509Certificate(pem).fingerprint256;
