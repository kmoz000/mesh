import { createSignal } from 'solid-js';

/** The live instrument readout, shared by the hero chip and the header strip. */
export interface Readout {
  /** marker frequency, MHz */
  freq: number;
  /** visible span, MHz */
  span: number;
  /** channel width once locked, MHz */
  bw: number;
  locked: boolean;
  phase: 'idle' | 'sweep' | 'lock' | 'zoom' | 'snap';
}

export const LOCKED_READOUT: Readout = {
  freq: 6595,
  span: 1200,
  bw: 160,
  locked: true,
  phase: 'idle',
};

const [readout, setReadoutSignal] = createSignal<Readout>({ ...LOCKED_READOUT, freq: 5925, locked: false });

export { readout };

let last = '';
export function setReadout(r: Readout) {
  const key = `${r.freq}|${r.span}|${r.locked}|${r.phase}`;
  if (key === last) return;
  last = key;
  setReadoutSignal(r);
}

export const fmtMHz = (v: number) => `${Math.round(v)} MHz`;
