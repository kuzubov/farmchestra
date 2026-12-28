// The region for components: a typed, reactive view of public/region.js, which the wall monitor uses too.

export interface Place {
  /** Time zone name, '' for own coordinates or an unknown zone. */
  zone: string;
  city: string;
  lat: number;
  lon: number;
}

export interface RegionChoice {
  /** '' = the time zone of the device; a zone name = its city; "own" = lat and lon. */
  place: string;
  lat: number;
  lon: number;
  /** month = from the 1st of March, June, ...; sun = from the equinoxes and solstices. */
  seasons: 'month' | 'sun';
  /** '' = the language of the device; a change needs the page loaded again. */
  lang: '' | 'en' | 'de' | 'fr' | 'it' | 'es';
  /** '' = as the device. */
  clock: '' | '24' | '12';
  /** Order of day, month and year; '' = as usual in the language. */
  dates: '' | 'dmy' | 'mdy' | 'ymd';
  /** g = grams and kilograms, oz = ounces and pounds. */
  weight: 'g' | 'oz';
}

export interface DateParts {
  weekday?: 'short' | 'long';
  day?: boolean;
  month?: 'short' | 'long';
  year?: boolean;
}

declare global {
  interface Window {
    farmRegion: {
      zones: string[];
      cityOf(zone: string): string;
      choice(): RegionChoice;
      place(): Place;
      devicePlace(): Place;
      sunTimes(date: Date): { rise: Date | null; set: Date | null };
      season(date: Date): string;
      deviceLanguage: string;
      serverText(message: string | undefined): string;
      clock(d: Date, seconds?: boolean): string;
      date(d: Date, parts?: DateParts): string;
      number(v: number, digits?: number): string;
      weight(g: number, digits?: number): string;
      smallWeight(g: number, digits?: number): string;
      bigWeight(g: number, digits?: number): string;
      bigUnit(): string;
      set(change: Partial<RegionChoice>): void;
      onChange(f: () => void): void;
    };
  }
}

const farm = window.farmRegion;

export const zones = farm.zones;
export const cityOf = farm.cityOf;
export const devicePlace = farm.devicePlace;
export const setRegion = farm.set;
export const deviceLanguage = farm.deviceLanguage;
/** What the server said, in the language of the page. */
export const serverText = farm.serverText;

const read = () => ({ choice: farm.choice(), place: farm.place(), season: farm.season(new Date()), sun: farm.sunTimes(new Date()) });
export const region = $state(read());

farm.onChange(() => Object.assign(region, read()));
// A page may stay open for days: a new day has its own sunrise and maybe its own season.
let day = new Date().toDateString();
setInterval(() => {
  const today = new Date().toDateString();
  if (today === day) return;
  day = today;
  Object.assign(region, read());
}, 60_000);
