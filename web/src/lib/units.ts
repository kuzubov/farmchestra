// Dates, times, numbers and weights as chosen in Settings > Region. The formats themselves are in public/region.js,
// which the wall monitor uses too. A component that shows them follows a change of the choice by itself.
import { region } from './region.svelte';
import type { DateParts } from './region.svelte';

const farm = window.farmRegion;
type When = Date | string | number;
const toDate = (t: When) => (t instanceof Date ? t : new Date(t));
/** Reading the choice here makes the caller depend on it. */
const now = () => region.choice && farm;

/** "14:35" or "2:35 PM". */
export const fmtClock = (t: When, seconds = false) => now().clock(toDate(t), seconds);
/** "28 Dec 2026"; parts leave out or lengthen: fmtDate(d, { year: false }), fmtDate(d, { month: 'long' }). */
export const fmtDate = (t: When, parts?: DateParts) => now().date(toDate(t), parts);
/** "28 Dec 14:35", with { year: true } "28 Dec 2026 14:35". */
export const fmtDateTime = (t: When, parts: DateParts = {}) => `${fmtDate(t, { year: false, ...parts })} ${fmtClock(t)}`;

/** A number with that many decimals and the decimal sign of the language. */
export const fmtNum = (v: number, digits = 0) => now().number(v, digits);
/** Grams as "850 g" or "1.25 kg" (or oz, lb). */
export const fmtWeight = (g: number, digits = 0) => now().weight(g, digits);
/** Grams as "1250 g" however many (or oz): what is left on a spool, what a print takes. */
export const fmtGrams = (g: number, digits = 0) => now().smallWeight(g, digits);
/** Grams as "12.3 kg" (or lb), never in grams. */
export const fmtKg = (g: number, digits = g >= 10000 ? 1 : 2) => `${now().bigWeight(g, digits)} ${now().bigUnit()}`;
/** For columns headed with kgUnit(): grams as a bare number of kg or lb. */
export const kgNum = (g: number, digits = 2) => now().bigWeight(g, digits);
export const kgUnit = () => now().bigUnit();
/** Hours as "9.5 h" or "12 h". */
export const fmtHours = (h: number) => `${hoursNum(h)} h`;
export const hoursNum = (h: number) => fmtNum(h, h >= 10 ? 0 : 1);
/** A day without a time, "2026-12-28", as a date. */
export const fmtDay = (iso: string, parts?: DateParts) => (iso ? fmtDate(`${iso.slice(0, 10)}T12:00:00`, parts) : '');
