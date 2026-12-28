import { say } from './lang';
// Report periods shared by the reports: [from, to] as YYYY-MM-DD ('' = open end).
export type Period = 'month' | 'last_month' | '30' | '90' | 'all';

export const periods: { id: Period; label: string }[] = [
  { id: 'month', label: say('This month') },
  { id: 'last_month', label: say('Last month') },
  { id: '30', label: say('Last 30 days') },
  { id: '90', label: say('Last 90 days') },
  { id: 'all', label: say('All time') },
];

function iso(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

export function periodRange(p: Period): [string, string] {
  const now = new Date();
  switch (p) {
    case 'month':
      return [iso(new Date(now.getFullYear(), now.getMonth(), 1)), ''];
    case 'last_month':
      return [iso(new Date(now.getFullYear(), now.getMonth() - 1, 1)), iso(new Date(now.getFullYear(), now.getMonth(), 0))];
    case '30':
      return [iso(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 29)), ''];
    case '90':
      return [iso(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 89)), ''];
    default:
      return ['', ''];
  }
}

// savedPeriod reads the period a report used last (localStorage key).
export function savedPeriod(key: string, fallback: Period = '30'): Period {
  const v = localStorage.getItem(key) as Period | null;
  return v && periods.some((p) => p.id === v) ? v : fallback;
}
