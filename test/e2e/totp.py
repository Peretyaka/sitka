"""Prints the current code for a base32 TOTP secret (independent of our own code)."""
import base64, hashlib, hmac, struct, sys, time

mac = hmac.new(base64.b32decode(sys.argv[1]), struct.pack(">Q", int(time.time()) // 30), hashlib.sha1).digest()
offset = mac[-1] & 15
print(f"{(struct.unpack('>I', mac[offset:offset + 4])[0] & 0x7FFFFFFF) % 10**6:06d}")
