// The theme for components: a typed, reactive view of public/theme.js, which the wall monitor uses too.

export interface Theme {
  id: string;
  name: string;
  tone: 'light' | 'dark';
}

/** one = always the same; time = day and night by the clock; device = as the device is set. */
export type ThemeMode = 'one' | 'time' | 'device';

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
export const theme = $state({ choice: farm.choice(), current: farm.current() });

farm.onChange(() => {
  theme.choice = farm.choice();
  theme.current = farm.current();
});
