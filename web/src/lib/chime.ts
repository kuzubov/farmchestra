// Sounds made in the browser (no audio files): an alarm for a stopped print
// and a soft chime for a finished one. Our own tones, not a printer maker's.
let audio: AudioContext | undefined;
let onChange: (() => void) | undefined;

function ctx(): AudioContext {
  if (!audio) {
    audio = new AudioContext();
    audio.onstatechange = () => onChange?.();
  }
  if (audio.state === 'suspended') audio.resume().catch(() => {});
  return audio;
}

// soundAllowed: the browser lets the page play sound. After a reload it
// does not until the page is clicked once.
export function soundAllowed(): boolean {
  return audio?.state === 'running';
}

// unlockSound tries to start the sound (allowed only inside a click or a
// key press, or when the browser trusts the page) and calls changed when
// the browser allows or blocks it.
export function unlockSound(changed?: () => void) {
  if (changed) onChange = changed;
  try {
    ctx();
  } catch {
    /* no audio */
  }
}

// tone plays one note: start (s from now), frequency, length (s), loudness.
function tone(
  a: AudioContext,
  at: number,
  f: number,
  len: number,
  vol: number,
  type: OscillatorType,
) {
  const o = a.createOscillator();
  const g = a.createGain();
  const t = a.currentTime + at;
  o.type = type;
  o.frequency.value = f;
  g.gain.setValueAtTime(0.0001, t);
  g.gain.exponentialRampToValueAtTime(vol, t + 0.02);
  g.gain.exponentialRampToValueAtTime(0.0001, t + len);
  o.connect(g).connect(a.destination);
  o.start(t);
  o.stop(t + len + 0.05);
}

// alarm: a print stopped and needs a person now.
export function alarm() {
  try {
    const a = ctx();
    for (const [at, f] of [
      [0, 880],
      [0.25, 660],
      [0.5, 880],
    ])
      tone(a, at, f, 0.2, 0.25, 'square');
  } catch {
    /* no audio */
  }
}

// chime: a print finished (a rising major chord, the last note held).
export function chime() {
  try {
    const a = ctx();
    for (const [at, f, len] of [
      [0, 523.25, 0.5],
      [0.16, 659.25, 0.5],
      [0.32, 783.99, 0.5],
      [0.48, 1046.5, 1.2],
    ])
      tone(a, at, f, len, 0.3, 'sine');
  } catch {
    /* no audio */
  }
}

// soundOn: the person has not turned the farm sounds off (the Sound button
// of the operator page).
export function soundOn(): boolean {
  return localStorage.getItem('operator.sound') !== 'off';
}

// sentTone: a plate was sliced, sent and started (two quick rising notes):
// the person can go on with the next one.
export function sentTone() {
  try {
    const a = ctx();
    for (const [at, f] of [
      [0, 784],
      [0.12, 1175],
    ])
      tone(a, at, f, 0.25, 0.3, 'triangle');
  } catch {
    /* no audio */
  }
}

// failTone: a start did not go through (two low falling notes).
export function failTone() {
  try {
    const a = ctx();
    for (const [at, f] of [
      [0, 330],
      [0.18, 247],
    ])
      tone(a, at, f, 0.3, 0.3, 'triangle');
  } catch {
    /* no audio */
  }
}
