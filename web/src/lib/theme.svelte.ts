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

export interface ThemeChoice {
  mode: ThemeMode;
  one: string;
  day: string;
  night: string;
  /** "HH:MM", local time of the browser. */
  dayFrom: string;
  nightFrom: string;
}

declare global {
  interface Window {
    farmTheme: {
      themes: Theme[];
      isDay(now: string, dayFrom: string, nightFrom: string): boolean;
      resolve(id: string): string;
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
export const theme = $state({ choice: farm.choice(), current: farm.current() });

farm.onChange(() => {
  theme.choice = farm.choice();
  theme.current = farm.current();
});
