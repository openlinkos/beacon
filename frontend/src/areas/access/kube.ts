// The console's side of a Kubernetes cluster: requests to the cluster through Beacon's proxy, the kinds
// of object the cluster's pages browse, and YAML for reading an object.
//
// Every request goes to /api/v1/kubernetes/clusters/NAME/proxy/PATH, the console's way to the proxy
// kubectl uses (internal/api/kubernetes.go): PATH is the Kubernetes API's own, and the proxy checks the
// access rules, sends the request with the credential Beacon keeps and records it, as for kubectl. The
// route wants the session's CSRF secret on every request, reads too. Beacon's own refusals come as the
// API's errors ({error, code}); the cluster's as a Kubernetes Status, which is read here into the same
// ApiError (code: its reason, such as Forbidden or NotFound). A 401 from a cluster says nothing of the
// console's session, so it never signs the person out.
import { ApiError, apiURL, csrf } from '../../lib/api'
import { msg } from '../../lib/i18n'

const kubeRoot = (cluster: string) => '/kubernetes/clusters/' + encodeURIComponent(cluster) + '/proxy'

type Query = Record<string, string | number | boolean | undefined | null>

// proxyURL is the address of path (the Kubernetes API's, from its first slash) on cluster, with query.
function proxyURL(cluster: string, path: string, query?: Query): string {
  return apiURL(kubeRoot(cluster) + path, query)
}

// TableAccept asks the API server to print a list as kubectl get does, with the objects' metadata only.
export const TableAccept = 'application/json;as=Table;g=meta.k8s.io;v=v1, application/json;as=Table;g=meta.k8s.io;v=v1beta1, application/json'

type KubeRequest = {
  query?: Query
  body?: unknown
  contentType?: string // of a write: application/json, application/merge-patch+json…
  accept?: string
  signal?: AbortSignal
}

// kubeFetch sends a request to cluster through the proxy and answers the response, or throws an ApiError.
export async function kubeFetch(cluster: string, method: string, path: string, options: KubeRequest = {}): Promise<Response> {
  const headers: Record<string, string> = { Accept: options.accept ?? 'application/json', 'X-CSRF-Token': csrf() }
  let body: string | undefined
  if (options.body !== undefined) {
    headers['Content-Type'] = options.contentType ?? 'application/json'
    body = JSON.stringify(options.body)
  }
  let response: Response
  try {
    response = await fetch(proxyURL(cluster, path, options.query), {
      method, headers, body, signal: options.signal, credentials: 'same-origin', redirect: 'error', cache: 'no-store',
    })
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') throw err
    throw new ApiError(0, 'network', err instanceof Error ? err.message : String(err))
  }
  if (!response.ok) throw await kubeError(response)
  return response
}

// kubeError reads a refusal: Beacon's ({error, code}) or the cluster's (a Status).
async function kubeError(response: Response): Promise<ApiError> {
  const data: { error?: unknown; code?: unknown; kind?: string; message?: string; reason?: string } = await response.json().catch(() => ({}))
  if (typeof data.code === 'string' && typeof data.error === 'string') return new ApiError(response.status, data.code, data.error)
  if (data.kind === 'Status') return new ApiError(response.status, data.reason ?? '', data.message || response.statusText)
  return new ApiError(response.status, '', response.statusText)
}

// kubeJSON sends a request and reads its JSON answer.
export async function kubeJSON<T>(cluster: string, method: string, path: string, options: KubeRequest = {}): Promise<T> {
  const response = await kubeFetch(cluster, method, path, options)
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

// ---- objects and lists

export type ObjectMeta = {
  name: string
  namespace?: string
  uid?: string
  resourceVersion?: string
  creationTimestamp?: string
  labels?: Record<string, string>
  annotations?: Record<string, string>
  managedFields?: unknown
}

export type KubeObject = { apiVersion?: string; kind?: string; metadata: ObjectMeta; spec?: Record<string, unknown>; status?: Record<string, unknown>; [key: string]: unknown }

export type TableColumn = { name: string; type: string; format?: string; description?: string; priority: number }
export type TableRow = { cells: unknown[]; object?: { metadata?: ObjectMeta } }
export type Table = { kind: 'Table'; columnDefinitions: TableColumn[]; rows: TableRow[] | null; metadata?: { continue?: string } }

// Kind is a kind of object the cluster's pages browse: its resource (as the API names it, and the
// page's address), its API and whether it lives in a namespace; and what its page offers.
export type Kind = {
  id: string
  label: string // marked with msg(), shown with t()
  kind: string // as the object names itself: Deployment
  api: string // /api/v1, /apis/apps/v1
  namespaced: boolean
  group: 'cluster' | 'workloads' | 'network' | 'configuration'
  icon: string
  wide?: string[] // columns kubectl shows only with -o wide that the list shows too
  scale?: boolean // has a scale subresource
  restart?: boolean // restarts by a change to its pod template, as kubectl rollout restart does
}

export const kinds: Kind[] = [
  { id: 'namespaces', label: msg('Namespaces'), kind: 'Namespace', api: '/api/v1', namespaced: false, group: 'cluster', icon: 'folder' },
  { id: 'nodes', label: msg('Nodes'), kind: 'Node', api: '/api/v1', namespaced: false, group: 'cluster', icon: 'server', wide: ['Internal-IP'] },
  { id: 'events', label: msg('Events'), kind: 'Event', api: '/api/v1', namespaced: true, group: 'cluster', icon: 'history' },
  { id: 'pods', label: msg('Pods'), kind: 'Pod', api: '/api/v1', namespaced: true, group: 'workloads', icon: 'container', wide: ['Node'] },
  { id: 'deployments', label: msg('Deployments'), kind: 'Deployment', api: '/apis/apps/v1', namespaced: true, group: 'workloads', icon: 'layers', scale: true, restart: true },
  { id: 'statefulsets', label: msg('StatefulSets'), kind: 'StatefulSet', api: '/apis/apps/v1', namespaced: true, group: 'workloads', icon: 'database', scale: true, restart: true },
  { id: 'daemonsets', label: msg('DaemonSets'), kind: 'DaemonSet', api: '/apis/apps/v1', namespaced: true, group: 'workloads', icon: 'network', restart: true },
  { id: 'jobs', label: msg('Jobs'), kind: 'Job', api: '/apis/batch/v1', namespaced: true, group: 'workloads', icon: 'play' },
  { id: 'cronjobs', label: msg('CronJobs'), kind: 'CronJob', api: '/apis/batch/v1', namespaced: true, group: 'workloads', icon: 'calendar-clock' },
  { id: 'services', label: msg('Services'), kind: 'Service', api: '/api/v1', namespaced: true, group: 'network', icon: 'plug' },
  { id: 'ingresses', label: msg('Ingresses'), kind: 'Ingress', api: '/apis/networking.k8s.io/v1', namespaced: true, group: 'network', icon: 'globe' },
  { id: 'configmaps', label: msg('ConfigMaps'), kind: 'ConfigMap', api: '/api/v1', namespaced: true, group: 'configuration', icon: 'file-cog' },
  { id: 'secrets', label: msg('Secrets'), kind: 'Secret', api: '/api/v1', namespaced: true, group: 'configuration', icon: 'key-round' },
]

// The groups of kinds, each with the colour its objects' pages have.
export const kindGroups: { id: Kind['group']; label: string }[] = [
  { id: 'cluster', label: msg('Cluster') },
  { id: 'workloads', label: msg('Workloads') },
  { id: 'network', label: msg('Network') },
  { id: 'configuration', label: msg('Configuration') },
]

export const kindOf = (id: string): Kind | undefined => kinds.find(k => k.id === id)

const seg = encodeURIComponent

// listPath is where kind is listed: in namespace, or in all of them.
export function listPath(kind: Kind, namespace?: string): string {
  return kind.api + (kind.namespaced && namespace ? '/namespaces/' + seg(namespace) : '') + '/' + kind.id
}

// objectPath is the path of one object of kind.
export function objectPath(kind: Kind, namespace: string | undefined, name: string): string {
  return listPath(kind, kind.namespaced ? namespace : undefined) + '/' + seg(name)
}

// pagePath is the console's page of an object (under /workspace).
export function pagePath(cluster: string, kind: Kind, namespace: string | undefined, name: string): string {
  return '/clusters/' + seg(cluster) + '/' + kind.id + (kind.namespaced ? '/' + seg(namespace ?? '') : '') + '/' + seg(name)
}

// ---- YAML, for reading an object

// What a YAML reader (1.1 or 1.2) would take for something other than a string: booleans and null,
// numbers in any of their forms, sexagesimals and dates.
const reserved = /^(?:~|null|true|false|yes|no|on|off|y|n)$/i
const number = /^[-+]?(?:[0-9][0-9_]*(?:\.[0-9_]*)?|\.[0-9]+)(?:e[-+]?[0-9]+)?$|^0x[0-9a-f_]+$|^0o?[0-7_]+$|^0b[01_]+$|^[-+]?\.(?:inf|nan)$|^[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+(?:\.[0-9_]*)?$|^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}/i

// plain reports whether s can be written as a plain YAML scalar and read back as the same string.
function plain(s: string): boolean {
  return s !== '' && !reserved.test(s) && !number.test(s) && /^[A-Za-z0-9_./][A-Za-z0-9 _./@=+,():#~%-]*$/.test(s) &&
    !s.endsWith(' ') && !s.endsWith(':') && !s.includes(': ') && !s.includes(' #')
}

function scalar(v: unknown): string {
  if (v === null || v === undefined) return 'null'
  if (typeof v === 'string') return plain(v) ? v : JSON.stringify(v)
  if (typeof v === 'number' || typeof v === 'boolean') return String(v)
  return JSON.stringify(v)
}

// block writes a string of several lines as a literal block, when YAML reads it back the same.
function block(s: string, indent: string): string | null {
  if (!s.includes('\n') || /[\r\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f\u0085\u2028\u2029]/.test(s) || /^[ \n]/.test(s)) return null
  const chomp = s.endsWith('\n') ? (s.endsWith('\n\n') ? '+' : '') : '-'
  const body = chomp === '-' ? s : s.replace(/\n+$/, m => (chomp === '+' ? m.slice(1) : ''))
  return '|' + chomp + '\n' + body.split('\n').map(l => (l ? indent + l : '')).join('\n')
}

const isMap = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

function lines(v: unknown, indent: string): string {
  if (isMap(v)) {
    const keys = Object.keys(v)
    if (keys.length === 0) return '{}'
    return keys.map(k => indent + scalar(k) + ':' + after(v[k], indent)).join('\n')
  }
  if (Array.isArray(v)) {
    if (v.length === 0) return '[]'
    return v.map(item => {
      if (isMap(item) && Object.keys(item).length > 0) return indent + '- ' + lines(item, indent + '  ').slice(indent.length + 2)
      if (Array.isArray(item) && item.length > 0) return indent + '- ' + lines(item, indent + '  ').slice(indent.length + 2)
      return indent + '- ' + (typeof item === 'string' ? block(item, indent + '  ') ?? scalar(item) : scalar(item))
    }).join('\n')
  }
  return indent + scalar(v)
}

// after writes what follows a key: a scalar on its line, a map indented under it, a list beside it.
function after(v: unknown, indent: string): string {
  if (isMap(v)) return Object.keys(v).length === 0 ? ' {}' : '\n' + lines(v, indent + '  ')
  if (Array.isArray(v)) return v.length === 0 ? ' []' : '\n' + lines(v, indent)
  if (typeof v === 'string') {
    const b = block(v, indent + '  ')
    if (b) return ' ' + b
  }
  return ' ' + scalar(v)
}

// toYAML writes a JSON value as YAML, keys in the order the API gave them, lists as kubectl writes them.
export function toYAML(v: unknown): string {
  return lines(v, '') + '\n'
}

// forReading is an object as kubectl get -o yaml shows it: without its managed fields.
export function forReading(o: KubeObject): KubeObject {
  if (!o.metadata?.managedFields) return o
  const { managedFields: _drop, ...metadata } = o.metadata
  void _drop
  return { ...o, metadata }
}

// ---- pods

export type ContainerStatus = { name: string; ready?: boolean; restartCount?: number; image?: string; state?: Record<string, { reason?: string; startedAt?: string; exitCode?: number }> }
export type Container = { name: string; image?: string }

// containersOf are a pod's containers, its init and ephemeral ones after them, with their status.
export function containersOf(pod: KubeObject): { name: string; image?: string; init: boolean; status?: ContainerStatus }[] {
  const spec = (pod.spec ?? {}) as { containers?: Container[]; initContainers?: Container[]; ephemeralContainers?: Container[] }
  const status = (pod.status ?? {}) as { containerStatuses?: ContainerStatus[]; initContainerStatuses?: ContainerStatus[]; ephemeralContainerStatuses?: ContainerStatus[] }
  const all = [...(status.containerStatuses ?? []), ...(status.initContainerStatuses ?? []), ...(status.ephemeralContainerStatuses ?? [])]
  const of = (c: Container, init: boolean) => ({ name: c.name, image: c.image, init, status: all.find(s => s.name === c.name) })
  return [...(spec.containers ?? []).map(c => of(c, false)), ...(spec.initContainers ?? []).map(c => of(c, true)), ...(spec.ephemeralContainers ?? []).map(c => of(c, true))]
}

// stateOf says how a container is: running, waiting (and why) or terminated (and why).
export function stateOf(s?: ContainerStatus): string {
  const [state, detail] = Object.entries(s?.state ?? {})[0] ?? []
  return state ? state + (detail?.reason ? ' · ' + detail.reason : '') : ''
}

// podState is how a pod is, in the word kubectl get shows: its phase, or why a container of it does not run.
export function podState(pod: KubeObject): string {
  type Statuses = { phase?: string; reason?: string; containerStatuses?: ContainerStatus[]; initContainerStatuses?: ContainerStatus[] }
  const status = (pod.status ?? {}) as Statuses
  if ((pod.metadata as { deletionTimestamp?: string }).deletionTimestamp) return 'Terminating'
  const why = (s?: ContainerStatus) => s?.state?.waiting?.reason ?? s?.state?.terminated?.reason
  const starting = status.initContainerStatuses?.find(s => !s.state?.running && s.state?.terminated?.exitCode !== 0 && why(s) && why(s) !== 'PodInitializing')
  if (starting) return 'Init:' + why(starting)
  const containers = status.containerStatuses ?? []
  const stopped = containers.map(why).find(Boolean)
  if (stopped && !(stopped === 'Completed' && containers.some(s => s.state?.running))) return stopped
  return status.reason || status.phase || ''
}
