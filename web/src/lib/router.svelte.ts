// Minimal hash router: #/operator, #/printers, #/printers/<id>, #/projects, #/projects/<id>, #/queue, #/manager[/<tab>[/<report>]], #/settings[/<item>]

export type Route =
  | { name: 'printers' }
  | { name: 'operator' }
  | { name: 'printer'; id: string }
  | { name: 'projects' }
  | { name: 'project'; id: number }
  | { name: 'queue'; project?: number; variant?: string }
  | { name: 'manager'; tab: ManagerTab; report?: string }
  | { name: 'settings'; item?: string };

export type ManagerTab = 'reports' | 'purchases' | 'stock' | 'plates' | 'nozzles' | 'parts' | 'service';

function parse(hash: string): Route {
  const [rawPath, query = ''] = hash.replace(/^#/, '').split('?');
  const path = rawPath || '/';
  const m = path.match(/^\/printers\/([^/]+)$/);
  if (m) return { name: 'printer', id: decodeURIComponent(m[1]) };
  const pm = path.match(/^\/projects\/(\d+)$/);
  if (pm) return { name: 'project', id: Number(pm[1]) };
  if (path === '/projects') return { name: 'projects' };
  if (path === '/queue') {
    const q = new URLSearchParams(query);
    const project = Number(q.get('project')) || undefined;
    return { name: 'queue', project, variant: project ? (q.get('variant') ?? '') : undefined };
  }
  const mm = path.match(/^\/manager(?:\/(reports|purchases|stock|plates|nozzles|parts|service)(?:\/([a-z-]+))?)?$/);
  if (mm) return { name: 'manager', tab: (mm[1] as ManagerTab) || 'reports', report: mm[2] };
  const sm = path.match(/^\/settings(?:\/([a-z-]+))?$/);
  if (sm) return { name: 'settings', item: sm[1] };
  if (path === '/operator') return { name: 'operator' };
  return { name: 'printers' };
}

export const router = $state({ route: parse(location.hash) });

window.addEventListener('hashchange', () => {
  router.route = parse(location.hash);
  window.scrollTo(0, 0);
});

export function printerHref(id: string): string {
  return `#/printers/${encodeURIComponent(id)}`;
}

/** The queue page with the "add task" form open for a product variant. */
export function queueAddHref(projectID: number, variant: string): string {
  return `#/queue?project=${projectID}&variant=${encodeURIComponent(variant)}`;
}

export function projectHref(id: number): string {
  return `#/projects/${id}`;
}
