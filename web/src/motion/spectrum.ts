import gsap from 'gsap';
import { setReadout, type Readout } from './readout';

interface Colors {
  line: string;
  signal: string;
  lock: string;
  bg: string;
  muted: string;
}

const LIGHT: Colors = { line: '#e5e7eb', signal: '#1a56db', lock: '#059669', bg: '#fafaf8', muted: '#6b7280' };
const DARK: Colors = { line: '#1e2530', signal: '#60a5fa', lock: '#34d399', bg: '#0c0f14', muted: '#8b95a5' };

const BAND_START = 5925;
const BAND_END = 7125;
const LOCK_FREQ = 6595;
const LOCK_BW = 160;
const BAND_SPAN = BAND_END - BAND_START;

function isDark(): boolean {
  const t = document.documentElement.getAttribute('data-theme');
  if (t === 'dark') return true;
  if (t === 'light') return false;
  return matchMedia('(prefers-color-scheme: dark)').matches;
}

function getColors(): Colors {
  return isDark() ? DARK : LIGHT;
}

export interface SpectrumHandle {
  destroy(): void;
  setProgress(p: number): void;
}

export function initSpectrum(canvas: HTMLCanvasElement): SpectrumHandle {
  const ctx = canvas.getContext('2d')!;
  let colors = getColors();
  let progress = 0;
  let noisePhase = 0;
  let destroyed = false;
  let dpr = 1;
  let w = 0;
  let h = 0;

  const noise = new Float32Array(512);
  for (let i = 0; i < noise.length; i++) noise[i] = Math.random() * 2 - 1;

  function resize() {
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    const rect = canvas.getBoundingClientRect();
    w = rect.width;
    h = rect.height;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  }

  function freqToX(freq: number): number {
    return ((freq - BAND_START) / BAND_SPAN) * w;
  }

  function sampleNoise(x: number, phase: number): number {
    const i = ((x * 3.7 + phase) % noise.length + noise.length) % noise.length;
    const i0 = Math.floor(i) % noise.length;
    const i1 = (i0 + 1) % noise.length;
    const f = i - Math.floor(i);
    return noise[i0] * (1 - f) + noise[i1] * f;
  }

  function drawGraticule() {
    ctx.strokeStyle = colors.line;
    ctx.lineWidth = 0.5;
    const freqStep = 100;
    for (let f = Math.ceil(BAND_START / freqStep) * freqStep; f <= BAND_END; f += freqStep) {
      const x = freqToX(f);
      ctx.beginPath();
      ctx.moveTo(x, 0);
      ctx.lineTo(x, h);
      ctx.stroke();
    }
    const rows = 6;
    for (let i = 1; i < rows; i++) {
      const y = (h / rows) * i;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(w, y);
      ctx.stroke();
    }
    ctx.font = `${Math.max(9, w * 0.012)}px "Space Mono", monospace`;
    ctx.fillStyle = colors.muted;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'top';
    for (let f = 6000; f <= 7100; f += 200) {
      const x = freqToX(f);
      ctx.fillText(`${f}`, x, h - 16);
    }
  }

  function drawTrace(sweepEnd: number) {
    const baseY = h * 0.72;
    const noiseAmp = h * 0.04;
    const peakHeight = h * 0.55;
    const lockX = freqToX(LOCK_FREQ);
    const halfBw = freqToX(LOCK_FREQ + LOCK_BW / 2) - lockX;
    const lockVisible = sweepEnd > LOCK_FREQ - LOCK_BW;
    const lockStrength = lockVisible
      ? Math.min(1, (sweepEnd - (LOCK_FREQ - LOCK_BW)) / LOCK_BW)
      : 0;

    if (lockStrength > 0.3) {
      const glow = ctx.createRadialGradient(lockX, baseY - peakHeight * lockStrength, 0, lockX, baseY - peakHeight * lockStrength * 0.5, halfBw * 2.5);
      const alpha = lockStrength * 0.15;
      glow.addColorStop(0, colors.lock + Math.round(alpha * 255).toString(16).padStart(2, '0'));
      glow.addColorStop(1, 'transparent');
      ctx.fillStyle = glow;
      ctx.fillRect(lockX - halfBw * 3, 0, halfBw * 6, h);
    }

    ctx.beginPath();
    ctx.strokeStyle = colors.signal;
    ctx.lineWidth = 1.5;
    ctx.lineJoin = 'round';

    const endX = freqToX(sweepEnd);
    const steps = Math.min(Math.ceil(w), 600);
    let started = false;

    for (let i = 0; i <= steps; i++) {
      const x = (i / steps) * w;
      if (x > endX + 2) break;
      const freq = BAND_START + (x / w) * BAND_SPAN;
      let y = baseY + sampleNoise(x * 0.5, noisePhase) * noiseAmp;
      const distFromLock = Math.abs(freq - LOCK_FREQ);
      if (distFromLock < LOCK_BW && lockStrength > 0) {
        const shape = Math.cos((distFromLock / LOCK_BW) * Math.PI * 0.5);
        const peak = shape * shape * peakHeight * lockStrength;
        y -= peak;
      }
      if (!started) { ctx.moveTo(x, y); started = true; }
      else ctx.lineTo(x, y);
    }
    ctx.stroke();

    if (lockStrength > 0.5) {
      const peakY = baseY - peakHeight * lockStrength;
      ctx.beginPath();
      ctx.arc(lockX, peakY, 3, 0, Math.PI * 2);
      ctx.fillStyle = colors.signal;
      ctx.fill();
    }
  }

  function draw() {
    ctx.clearRect(0, 0, w, h);
    drawGraticule();
    const sweepFreq = BAND_START + progress * BAND_SPAN;
    drawTrace(sweepFreq);
  }

  function tick(time: number) {
    if (destroyed) return;
    noisePhase = time * 0.4;
    draw();
  }

  function onThemeChange() {
    colors = getColors();
  }

  function onResize() {
    resize();
    draw();
  }

  resize();
  draw();
  gsap.ticker.add(tick);
  document.addEventListener('themechange', onThemeChange);
  window.addEventListener('resize', onResize);

  return {
    destroy() {
      destroyed = true;
      gsap.ticker.remove(tick);
      document.removeEventListener('themechange', onThemeChange);
      window.removeEventListener('resize', onResize);
    },
    setProgress(p: number) {
      progress = Math.max(0, Math.min(1, p));
      const freq = BAND_START + progress * BAND_SPAN;
      const locked = progress > 0.55;
      const phase: Readout['phase'] = locked ? 'lock' : progress > 0.05 ? 'sweep' : 'idle';
      setReadout({
        freq: locked ? LOCK_FREQ : Math.round(freq),
        span: 1200,
        bw: LOCK_BW,
        locked,
        phase,
      });
    },
  };
}
