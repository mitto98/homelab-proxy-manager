import { z } from 'zod'
import type { Entrypoint, EntrypointInput } from '@/api/client'

// Mirrors only the simple rules of EntrypointInput in api/openapi.yaml and
// internal/model/entrypoint.go. The server stays the final validator (a port
// clash with another listener, a name already taken), and its errors are shown
// on the matching field.

/** An IPv4 or IPv6 literal, without a zone (`%eth0`) or brackets. */
function isIpLiteral(v: string): boolean {
  const parts = v.split('.')
  if (parts.length === 4) {
    return parts.every((p) => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255)
  }
  if (!v.includes(':') || !/^[0-9a-f:.]+$/i.test(v)) return false
  try {
    new URL(`http://[${v}]`)
    return true
  } catch {
    return false
  }
}

const PORT_RANGE = 'The port must be between 1 and 65535'

// A number input yields '' when empty. An empty optional port means "none".
const emptyTo = (fallback: unknown) => (v: unknown) => (v === '' || v === undefined ? fallback : v)

export const entrypointFormSchema = z
  .object({
    name: z
      .string()
      .trim()
      .min(1, 'Enter a name')
      .max(64, 'The name must be at most 64 characters'),
    bindIp: z
      .string()
      .trim()
      .refine(
        (v) => v === '' || isIpLiteral(v),
        'Enter an IP address, or leave it empty for every interface',
      ),
    httpsPort: z.coerce
      .number({ invalid_type_error: 'Enter a port number' })
      .int('The port must be a whole number')
      .min(1, PORT_RANGE)
      .max(65535, PORT_RANGE),
    // Empty means HTTPS only: no plain-HTTP listener.
    httpPort: z.preprocess(
      emptyTo(null),
      z.coerce
        .number({ invalid_type_error: 'Enter a port number' })
        .int('The port must be a whole number')
        .min(1, PORT_RANGE)
        .max(65535, PORT_RANGE)
        .nullable(),
    ),
    // Empty (or 0) means the same port as httpsPort: what clients connect to.
    publicHttpsPort: z.preprocess(
      emptyTo(0),
      z.coerce
        .number({ invalid_type_error: 'Enter a port number' })
        .int('The port must be a whole number')
        .min(0, PORT_RANGE)
        .max(65535, PORT_RANGE),
    ),
    // What answers a domain no enabled host serves. The upstream fields are
    // checked for `forward` and `passthrough` (superRefine below), so hidden leftovers never block.
    catchAll: z.enum(['none', 'page', 'forward', 'passthrough']),
    catchAllScheme: z.enum(['http', 'https']),
    catchAllHost: z.string().trim(),
    catchAllPort: z.preprocess(
      emptyTo(null),
      z.coerce.number({ invalid_type_error: 'Enter a port number' }).nullable(),
    ),
    catchAllSkipTlsVerify: z.boolean(),
    catchAllProxyProtocol: z.boolean(),
  })
  .refine((v) => v.httpPort === null || v.httpPort !== v.httpsPort, {
    message: 'The HTTP and HTTPS ports must differ',
    path: ['httpPort'],
  })
  .superRefine((v, ctx) => {
    if (v.catchAll !== 'forward' && v.catchAll !== 'passthrough') return
    if (v.catchAllHost === '') {
      ctx.addIssue({ code: 'custom', path: ['catchAllHost'], message: 'Enter the upstream host' })
    }
    if (v.catchAllPort === null) {
      ctx.addIssue({ code: 'custom', path: ['catchAllPort'], message: 'Enter a port number' })
    } else if (!Number.isInteger(v.catchAllPort)) {
      ctx.addIssue({
        code: 'custom',
        path: ['catchAllPort'],
        message: 'The port must be a whole number',
      })
    } else if (v.catchAllPort < 1 || v.catchAllPort > 65535) {
      ctx.addIssue({ code: 'custom', path: ['catchAllPort'], message: PORT_RANGE })
    }
  })

export type EntrypointFormValues = z.output<typeof entrypointFormSchema>

/** The request fields a 400 can name that have an input on the form. */
export const entrypointFormFields = [
  'name',
  'bindIp',
  'httpPort',
  'httpsPort',
  'publicHttpsPort',
  'catchAll',
  'catchAllScheme',
  'catchAllHost',
  'catchAllPort',
  'catchAllSkipTlsVerify',
  'catchAllProxyProtocol',
] as const
export type EntrypointFormField = (typeof entrypointFormFields)[number]

/** What a new entrypoint starts with: HTTPS only on 8443, every interface. */
export function entrypointToFormValues(ep: Entrypoint | null): EntrypointFormValues {
  if (!ep) {
    return {
      name: '',
      bindIp: '',
      httpPort: null,
      httpsPort: 8443,
      publicHttpsPort: 0,
      catchAll: 'none',
      catchAllScheme: 'http',
      catchAllHost: '',
      catchAllPort: null,
      catchAllSkipTlsVerify: false,
      catchAllProxyProtocol: false,
    }
  }
  return {
    name: ep.name,
    bindIp: ep.bindIp,
    httpPort: ep.httpPort,
    httpsPort: ep.httpsPort,
    publicHttpsPort: ep.publicHttpsPort,
    catchAll: ep.catchAll,
    catchAllScheme: ep.catchAllScheme,
    catchAllHost: ep.catchAllHost,
    catchAllPort: ep.catchAllPort || null,
    catchAllSkipTlsVerify: ep.catchAllSkipTlsVerify,
    catchAllProxyProtocol: ep.catchAllProxyProtocol,
  }
}

export function entrypointValuesToInput(v: EntrypointFormValues): EntrypointInput {
  // Only `forward` and `passthrough` send upstream fields. Otherwise the server gets the cleared values.
  const forward = v.catchAll === 'forward'
  const passthrough = v.catchAll === 'passthrough'
  const upstream = forward || passthrough
  const scheme = forward ? v.catchAllScheme : 'http'
  return {
    name: v.name.trim(),
    bindIp: v.bindIp.trim(),
    httpPort: v.httpPort,
    httpsPort: v.httpsPort,
    publicHttpsPort: v.publicHttpsPort,
    catchAll: v.catchAll,
    catchAllScheme: scheme,
    catchAllHost: upstream ? v.catchAllHost.trim() : '',
    catchAllPort: upstream ? (v.catchAllPort ?? 0) : 0,
    catchAllSkipTlsVerify: scheme === 'https' && v.catchAllSkipTlsVerify,
    catchAllProxyProtocol: passthrough && v.catchAllProxyProtocol,
  }
}

/** The names of a host's entrypoints, in the order the host lists them. */
export function entrypointNames(ids: number[], entrypoints: Entrypoint[]): string[] {
  return ids.map((id) => entrypoints.find((e) => e.id === id)?.name ?? `Entrypoint ${id}`)
}

/**
 * The entrypoints a new host starts on: the first one (the oldest), shown
 * ticked so the user sees and can change it. None while there are none.
 */
export function newHostEntrypointIds(entrypoints: Entrypoint[]): number[] {
  return entrypoints.length > 0 ? [entrypoints[0].id] : []
}

/** The ids with one entrypoint added or removed: sorted and without duplicates, as the server keeps them. */
export function toggleEntrypointId(ids: number[], id: number, on: boolean): number[] {
  const rest = ids.filter((x) => x !== id)
  return (on ? [...rest, id] : rest).sort((a, b) => a - b)
}
