import createClient, { type Middleware } from 'openapi-fetch'
import type { components, paths } from './schema'

export type User = components['schemas']['User']
export type UserCreate = components['schemas']['UserCreate']
export type UserUpdate = components['schemas']['UserUpdate']
export type PasswordChange = components['schemas']['PasswordChange']
export type Credentials = components['schemas']['Credentials']
export type Status = components['schemas']['Status']
export type Host = components['schemas']['Host']
export type HostInput = components['schemas']['HostInput']
export type RedirectionHost = components['schemas']['RedirectionHost']
export type RedirectionHostInput = components['schemas']['RedirectionHostInput']
export type HostStatus = components['schemas']['HostStatus']
export type SystemStatus = components['schemas']['SystemStatus']
export type SystemWarning = components['schemas']['SystemWarning']
export type AcmeResolver = components['schemas']['AcmeResolver']
export type AcmeResolverInput = components['schemas']['AcmeResolverInput']
export type Entrypoint = components['schemas']['Entrypoint']
export type EntrypointInput = components['schemas']['EntrypointInput']
export type CustomCertificate = components['schemas']['CustomCertificate']
export type CustomCertificateCreate = components['schemas']['CustomCertificateCreate']
export type CustomCertificateUpdate = components['schemas']['CustomCertificateUpdate']
export type CertificateAuthority = components['schemas']['CertificateAuthority']
export type CertificateAuthorityUpload = components['schemas']['CertificateAuthorityUpload']
export type CertificateAuthorityGenerate = components['schemas']['CertificateAuthorityGenerate']
export type IssueCertificateRequest = components['schemas']['IssueCertificateRequest']
export type IssuedCertificates = components['schemas']['IssuedCertificates']
export type IssuedCertificate = components['schemas']['IssuedCertificate']
export type AccessList = components['schemas']['AccessList']
export type AccessListInput = components['schemas']['AccessListInput']
export type AccessListUserInput = components['schemas']['AccessListUserInput']
export type Settings = components['schemas']['Settings']
export type SettingsInput = components['schemas']['SettingsInput']
export type DnsSettings = components['schemas']['DnsSettings']
export type DnsSettingsInput = components['schemas']['DnsSettingsInput']
export type LogSettings = components['schemas']['LogSettings']
export type Updates = components['schemas']['Updates']
export type ComponentVersion = components['schemas']['ComponentVersion']
export type TraefikUpdate = components['schemas']['TraefikUpdate']

/** A mutation's result plus whether the server restarted Traefik to apply it. */
export interface Applied<T> {
  data: T
  traefikRestarted: boolean
}

/** The domains a refused resolver deletion lists (the body of its 409). */
export type ResolverInUse = components['schemas']['ResolverInUse']

/** An error answer from the API (`{error, field?}`), or a failure to get one. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** The request field a validation error is about, when the server names one. */
    readonly field?: string,
    /** For a refused resolver or entrypoint deletion: the domains of the hosts that use it. */
    readonly domains?: string[],
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

// The server answers 415 to any state-changing request without a JSON content
// type, including bodiless ones such as logout. openapi-fetch only sets the
// header when there is a body, so set it for every non-GET request here.
const jsonContentType: Middleware = {
  onRequest({ request }) {
    if (
      request.method !== 'GET' &&
      request.method !== 'HEAD' &&
      !request.headers.has('Content-Type')
    ) {
      request.headers.set('Content-Type', 'application/json')
    }
    return request
  },
}

// Called when any answer is a 401. The app registers one handler (main.ts) that
// ends the session in the UI; it is a hook rather than an import so this file
// stays free of the stores. Whether the 401 means "session expired" (a signed-in
// user) or "wrong password" (login) is the handler's call.
let unauthorizedHandler: (() => void) | null = null
export function setUnauthorizedHandler(handler: (() => void) | null) {
  unauthorizedHandler = handler
}
const notifyUnauthorized: Middleware = {
  onResponse({ response }) {
    if (response.status === 401) unauthorizedHandler?.()
    return undefined
  },
}

export function createApi(fetchImpl: typeof fetch = (...args) => globalThis.fetch(...args)) {
  const client = createClient<paths>({
    // Absolute because Request (in Node, under test) rejects relative URLs.
    baseUrl: `${globalThis.location.origin}/api`,
    credentials: 'same-origin',
    fetch: fetchImpl,
  })
  client.use(jsonContentType)
  client.use(notifyUnauthorized)

  /** Resolves with the data or throws an ApiError. */
  async function run<T>(
    call: Promise<{ data?: T; error?: unknown; response: Response }>,
  ): Promise<T> {
    return (await runApplied(call)).data
  }

  /**
   * Like run, for mutations: also reports the X-Traefik-Restarted response
   * header, which the server sends on every successful mutation.
   */
  async function runApplied<T>(
    call: Promise<{ data?: T; error?: unknown; response: Response }>,
  ): Promise<Applied<T>> {
    let result
    try {
      result = await call
    } catch {
      throw new ApiError(0, 'Could not reach the server')
    }
    if (result.error !== undefined) {
      const e = result.error as
        | (Partial<components['schemas']['Error']> & { domains?: unknown; certificates?: unknown })
        | undefined
      throw new ApiError(
        result.response.status,
        typeof e?.error === 'string' ? e.error : `Unexpected response (${result.response.status})`,
        e?.field,
        // A refused authority deletion lists the certificates it signed in the same slot.
        Array.isArray(e?.domains)
          ? e.domains.map(String)
          : Array.isArray(e?.certificates)
            ? e.certificates.map(String)
            : undefined,
      )
    }
    return {
      data: result.data as T,
      traefikRestarted: result.response.headers.get('X-Traefik-Restarted') === 'true',
    }
  }

  return {
    getStatus: () => run(client.GET('/status')),
    /** The signed-in user, or null when there is no valid session. */
    async getMe(): Promise<User | null> {
      try {
        return await run(client.GET('/auth/me'))
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null
        throw e
      }
    },
    setup: (body: Credentials) => run(client.POST('/setup', { body })),
    login: (body: Credentials) => run(client.POST('/auth/login', { body })),
    logout: () => run(client.POST('/auth/logout')),
    listUsers: () => run(client.GET('/users')),
    createUser: (body: UserCreate) => run(client.POST('/users', { body })),
    updateUser: (id: number, body: UserUpdate) =>
      run(client.PUT('/users/{id}', { params: { path: { id } }, body })),
    deleteUser: (id: number) => run(client.DELETE('/users/{id}', { params: { path: { id } } })),
    changeOwnPassword: (body: PasswordChange) => run(client.POST('/auth/password', { body })),
    listHosts: () => run(client.GET('/hosts')),
    createHost: (body: HostInput) => run(client.POST('/hosts', { body })),
    updateHost: (id: number, body: HostInput) =>
      run(client.PUT('/hosts/{id}', { params: { path: { id } }, body })),
    deleteHost: (id: number) => run(client.DELETE('/hosts/{id}', { params: { path: { id } } })),
    listRedirectionHosts: () => run(client.GET('/redirection-hosts')),
    createRedirectionHost: (body: RedirectionHostInput) =>
      run(client.POST('/redirection-hosts', { body })),
    updateRedirectionHost: (id: number, body: RedirectionHostInput) =>
      run(client.PUT('/redirection-hosts/{id}', { params: { path: { id } }, body })),
    deleteRedirectionHost: (id: number) =>
      run(client.DELETE('/redirection-hosts/{id}', { params: { path: { id } } })),
    /** One status per host, from a single Traefik read (the table polls this). */
    listHostStatuses: () => run(client.GET('/hosts/status')),
    getSystemStatus: () => run(client.GET('/system/status')),
    getUpdates: () => run(client.GET('/system/updates')),
    setUpdateCheck: (enabled: boolean) =>
      runApplied(client.PUT('/system/updates', { body: { enabled } })),
    /** The running or the latest update or revert of Traefik. */
    getTraefikUpdate: () => run(client.GET('/system/traefik-update')),
    /** Starts the update to `version`, the one the daily check offers; answers at once. */
    startTraefikUpdate: (version: string) =>
      run(client.POST('/system/traefik-update', { body: { version } })),
    /** Starts the return to the Traefik that ran before the latest update. */
    revertTraefikUpdate: () => run(client.POST('/system/traefik-update/revert')),
    listResolvers: () => run(client.GET('/acme-resolvers')),
    createResolver: (body: AcmeResolverInput) =>
      runApplied(client.POST('/acme-resolvers', { body })),
    updateResolver: (id: number, body: AcmeResolverInput) =>
      runApplied(client.PUT('/acme-resolvers/{id}', { params: { path: { id } }, body })),
    deleteResolver: (id: number) =>
      runApplied(client.DELETE('/acme-resolvers/{id}', { params: { path: { id } } })),
    listEntrypoints: () => run(client.GET('/entrypoints')),
    createEntrypoint: (body: EntrypointInput) => runApplied(client.POST('/entrypoints', { body })),
    updateEntrypoint: (id: number, body: EntrypointInput) =>
      runApplied(client.PUT('/entrypoints/{id}', { params: { path: { id } }, body })),
    deleteEntrypoint: (id: number) =>
      runApplied(client.DELETE('/entrypoints/{id}', { params: { path: { id } } })),
    listCertificates: () => run(client.GET('/custom-certificates')),
    createCertificate: (body: CustomCertificateCreate) =>
      runApplied(client.POST('/custom-certificates', { body })),
    updateCertificate: (id: number, body: CustomCertificateUpdate) =>
      runApplied(client.PUT('/custom-certificates/{id}', { params: { path: { id } }, body })),
    deleteCertificate: (id: number) =>
      runApplied(client.DELETE('/custom-certificates/{id}', { params: { path: { id } } })),
    listAuthorities: () => run(client.GET('/certificate-authorities')),
    generateAuthority: (body: CertificateAuthorityGenerate) =>
      runApplied(client.POST('/certificate-authorities/generate', { body })),
    uploadAuthority: (body: CertificateAuthorityUpload) =>
      runApplied(client.POST('/certificate-authorities', { body })),
    deleteAuthority: (id: number) =>
      runApplied(client.DELETE('/certificate-authorities/{id}', { params: { path: { id } } })),
    issueCertificate: (id: number, body: IssueCertificateRequest) =>
      runApplied(
        client.POST('/certificate-authorities/{id}/issue', { params: { path: { id } }, body }),
      ),
    reissueCertificate: (id: number, validityDays: number) =>
      runApplied(
        client.POST('/custom-certificates/{id}/reissue', {
          params: { path: { id } },
          body: { validityDays },
        }),
      ),
    /**
     * The PEM private key of a certificate a local CA signed. The server refuses
     * (400) any other certificate; the text is kept in memory only to save it.
     */
    downloadCertificatePrivateKey: (id: number) =>
      run(
        client.GET('/custom-certificates/{id}/private-key', {
          params: { path: { id } },
          parseAs: 'text',
        }),
      ),
    /** Certificates Traefik issued, from acme.json (best effort; never an error for the file). */
    listIssuedCertificates: () => run(client.GET('/certificates/issued')),
    /** Deletes one from acme.json and restarts Traefik, which requests a new one if a host needs it. */
    deleteIssuedCertificate: (id: string) =>
      runApplied(client.DELETE('/certificates/issued/{id}', { params: { path: { id } } })),
    listAccessLists: () => run(client.GET('/access-lists')),
    createAccessList: (body: AccessListInput) => runApplied(client.POST('/access-lists', { body })),
    updateAccessList: (id: number, body: AccessListInput) =>
      runApplied(client.PUT('/access-lists/{id}', { params: { path: { id } }, body })),
    deleteAccessList: (id: number) =>
      runApplied(client.DELETE('/access-lists/{id}', { params: { path: { id } } })),
    getSettings: () => run(client.GET('/settings')),
    updateSettings: (body: SettingsInput) => runApplied(client.PUT('/settings', { body })),
    getDnsSettings: () => run(client.GET('/settings/dns')),
    updateDnsSettings: (body: DnsSettingsInput) =>
      runApplied(client.PUT('/settings/dns', { body })),
    listDnsProviders: async () => (await run(client.GET('/dns-providers'))).providers,
    getLogSettings: () => run(client.GET('/settings/logs')),
    updateLogSettings: (body: LogSettings) => runApplied(client.PUT('/settings/logs', { body })),
    /** The lines of a log: the last ones, or with `after` the lines written since. */
    readLog: (source: 'traefik' | 'access', after?: number) =>
      run(
        client.GET('/logs/{source}', {
          params: { path: { source }, query: after === undefined ? {} : { after } },
        }),
      ),
  }
}

export type Api = ReturnType<typeof createApi>

export const api = createApi()
