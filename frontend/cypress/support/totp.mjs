/* eslint-env node, es2020 */
import { createHmac } from 'node:crypto'

const STEP_SECONDS = 30
const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'

// Last time step handed out per secret. The server rejects a step it has already accepted.
const lastStep = new Map()

// base32Decode turns an authenticator secret into the raw key bytes.
function base32Decode (secret) {
  let bits = ''
  for (const char of secret.replace(/=+$/, '').toUpperCase()) {
    const value = BASE32.indexOf(char)
    if (value < 0) throw new Error(`invalid base32 character: ${char}`)
    bits += value.toString(2).padStart(5, '0')
  }
  const bytes = []
  for (let i = 0; i + 8 <= bits.length; i += 8) bytes.push(parseInt(bits.slice(i, i + 8), 2))
  return Buffer.from(bytes)
}

// codeForStep returns the six-digit RFC 6238 code for one 30-second step.
function codeForStep (secret, step) {
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(step))
  const hmac = createHmac('sha1', base32Decode(secret)).update(counter).digest()
  const offset = hmac[hmac.length - 1] & 0x0f
  const value = (hmac.readUInt32BE(offset) & 0x7fffffff) % 1000000
  return String(value).padStart(6, '0')
}

// nextCode returns a code the server has not seen yet, waiting for the next step when the allowed ones are used up.
export async function nextCode (secret) {
  for (;;) {
    const now = Math.floor(Date.now() / 1000 / STEP_SECONDS)
    const step = Math.max(now, (lastStep.get(secret) ?? -1) + 1)
    // The server accepts the current step and one step on either side.
    if (step <= now + 1) {
      lastStep.set(secret, step)
      return codeForStep(secret, step)
    }
    await new Promise((resolve) => setTimeout(resolve, 1000))
  }
}
