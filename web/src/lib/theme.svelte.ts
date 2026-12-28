// The theme for components: a typed, reactive view of public/theme.js, which the wall monitor uses too.

export interface Theme {
  id: string;
  name: string;
  tone: 'light' | 'dark';
  /** The picture behind the page: spring, hearts, ...; "season" stands for the season it is now. */
  scene?: string;
}

/** one = always the same; time = day and night by the clock; sun = by sunrise and sunset; device = as the device is set. */
export type ThemeMode = 'one' | 'time' | 'sun' | 'device';

export type HolidayId = 'halloween' | 'christmas' | 'newyear' | 'easter';

/** Days as "MM-DD", both included; Easter as days before and after Easter Sunday. */
export interface Holiday {
  on: boolean;
  from?: string;
  to?: string;
  before?: number;
  after?: number;
}

export interface ThemeChoice {
  mode: ThemeMode;
  one: string;
  day: string;
  night: string;
  /** "HH:MM", local time of the browser. */
  dayFrom: string;
  nightFrom: string;
  /** A holiday that is on takes the place of the chosen theme on its days. */
  holidays: Record<HolidayId, Holiday>;
}

declare global {
  interface Window {
    farmTheme: {
      themes: Theme[];
      isDay(now: string, dayFrom: string, nightFrom: string): boolean;
      resolve(id: string): string;
      holiday(): HolidayId | '';
      holidayDays(id: HolidayId): { from: Date; to: Date; now: boolean };
      preview(id: string): Promise<string>;
      choice(): ThemeChoice;
      current(): string;
      set(change: Partial<ThemeChoice>): void;
      onChange(f: () => void): void;
    };
  }
}

const farm = window.farmTheme;

export const themes = farm.themes;
export const setTheme = farm.set;
export const resolveTheme = farm.resolve;
export const themePreview = farm.preview;
export const holidayDays = farm.holidayDays;
export const theme = $state({ choice: farm.choice(), current: farm.current(), holiday: farm.holiday() });

farm.onChange(() => {
  theme.choice = farm.choice();
  theme.current = farm.current();
  theme.holiday = farm.holiday();
});
