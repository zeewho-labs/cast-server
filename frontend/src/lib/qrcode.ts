// Pure-TypeScript ISO/IEC 18004 Byte-mode UTF-8 QR Code Encoder (ECC Level M, Versions 1..14)
// Zero external dependencies, zero CDN fetches, deterministic SVG matrix output.

export interface QrMatrix {
  version: number;
  size: number;
  modules: Uint8Array; // 1 = dark, 0 = light, row-major (r * size + c)
}

export interface QrSvgModel {
  version: number;
  size: number;
  viewBoxSize: number;
  dataPath: string;
  finders: ReadonlyArray<{ x: number; y: number }>;
}

// [ecCodewordsPerBlock, g1Blocks, g1DataCW, g2Blocks, g2DataCW] for ECC Level M, Versions 1..14
const ECC_M_TABLE: ReadonlyArray<readonly [number, number, number, number, number]> = [
  [0, 0, 0, 0, 0], // dummy index 0
  [10, 1, 16, 0, 0], // V1  (cap 14 B)
  [16, 1, 28, 0, 0], // V2  (cap 26 B)
  [26, 1, 44, 0, 0], // V3  (cap 42 B)
  [18, 2, 32, 0, 0], // V4  (cap 62 B)
  [24, 2, 43, 0, 0], // V5  (cap 84 B)
  [16, 4, 27, 0, 0], // V6  (cap 106 B)
  [18, 4, 31, 0, 0], // V7  (cap 122 B)
  [22, 2, 38, 2, 39], // V8  (cap 152 B)
  [22, 3, 36, 2, 37], // V9  (cap 180 B)
  [26, 4, 43, 1, 44], // V10 (cap 213 B)
  [30, 1, 50, 4, 51], // V11 (cap 251 B)
  [22, 6, 36, 2, 37], // V12 (cap 287 B)
  [22, 8, 37, 1, 38], // V13 (cap 331 B)
  [24, 4, 40, 5, 41], // V14 (cap 362 B)
];

const ALIGNMENT_CENTERS: ReadonlyArray<readonly number[]> = [
  [],
  [], // V1
  [6, 18], // V2
  [6, 22], // V3
  [6, 26], // V4
  [6, 30], // V5
  [6, 34], // V6
  [6, 22, 38], // V7
  [6, 24, 42], // V8
  [6, 26, 46], // V9
  [6, 28, 50], // V10
  [6, 30, 54], // V11
  [6, 32, 58], // V12
  [6, 34, 62], // V13
  [6, 26, 46, 66], // V14
];

const utf8Encoder = new TextEncoder();

// GF(256) with primitive polynomial x^8 + x^4 + x^3 + x^2 + 1 (0x11d)
const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) {
      x ^= 0x11d;
    }
  }
  for (let i = 255; i < 512; i++) {
    GF_EXP[i] = GF_EXP[i - 255];
  }
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

const rsGenCache = new Map<number, Uint8Array>();

function getRsGenerator(degree: number): Uint8Array {
  const cached = rsGenCache.get(degree);
  if (cached) return cached;
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const root = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], root);
    }
    poly = next;
  }
  rsGenCache.set(degree, poly);
  return poly;
}

function rsRemainder(data: Uint8Array, ecCount: number): Uint8Array {
  const gen = getRsGenerator(ecCount);
  const rem = new Uint8Array(ecCount);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ rem[0];
    rem.copyWithin(0, 1);
    rem[ecCount - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecCount; j++) {
        rem[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return rem;
}

function selectVersion(byteLen: number): number {
  for (let v = 1; v < ECC_M_TABLE.length; v++) {
    const [, g1b, g1d, g2b, g2d] = ECC_M_TABLE[v];
    const totalDataCW = g1b * g1d + g2b * g2d;
    const countBits = v <= 9 ? 8 : 16;
    const neededBits = 4 + countBits + byteLen * 8;
    if (neededBits <= totalDataCW * 8) {
      return v;
    }
  }
  return -1;
}

function encodeDataCodewords(bytes: Uint8Array, version: number): Uint8Array {
  const [, g1b, g1d, g2b, g2d] = ECC_M_TABLE[version];
  const totalDataCW = g1b * g1d + g2b * g2d;
  const maxBits = totalDataCW * 8;
  const out = new Uint8Array(totalDataCW);

  let bitPos = 0;
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) {
      if ((val >>> i) & 1) {
        out[bitPos >>> 3] |= 1 << (7 - (bitPos & 7));
      }
      bitPos++;
    }
  };

  // Byte mode indicator (0100) + character count indicator
  pushBits(0b0100, 4);
  pushBits(bytes.length, version <= 9 ? 8 : 16);
  for (let i = 0; i < bytes.length; i++) {
    pushBits(bytes[i], 8);
  }

  // Terminator (up to 4 zero bits)
  const term = Math.min(4, maxBits - bitPos);
  bitPos += term;

  // Pad to byte boundary
  if (bitPos & 7) {
    bitPos += 8 - (bitPos & 7);
  }

  // Alternating pad codewords 0xEC, 0x11
  let byteIdx = bitPos >>> 3;
  let padToggle = 0;
  while (byteIdx < totalDataCW) {
    out[byteIdx++] = padToggle === 0 ? 0xec : 0x11;
    padToggle ^= 1;
  }

  return out;
}

function buildFinalCodewords(dataCW: Uint8Array, version: number): Uint8Array {
  const [ecCount, g1b, g1d, g2b, g2d] = ECC_M_TABLE[version];
  const blocks: Uint8Array[] = [];
  const eccBlocks: Uint8Array[] = [];

  let offset = 0;
  for (let i = 0; i < g1b; i++) {
    const slice = dataCW.subarray(offset, offset + g1d);
    blocks.push(slice);
    eccBlocks.push(rsRemainder(slice, ecCount));
    offset += g1d;
  }
  for (let i = 0; i < g2b; i++) {
    const slice = dataCW.subarray(offset, offset + g2d);
    blocks.push(slice);
    eccBlocks.push(rsRemainder(slice, ecCount));
    offset += g2d;
  }

  const totalBlocks = blocks.length;
  const maxDataLen = Math.max(g1d, g2d);
  const totalOut = dataCW.length + totalBlocks * ecCount;
  const out = new Uint8Array(totalOut);
  let pos = 0;

  for (let i = 0; i < maxDataLen; i++) {
    for (let b = 0; b < totalBlocks; b++) {
      if (i < blocks[b].length) {
        out[pos++] = blocks[b][i];
      }
    }
  }
  for (let i = 0; i < ecCount; i++) {
    for (let b = 0; b < totalBlocks; b++) {
      out[pos++] = eccBlocks[b][i];
    }
  }

  return out;
}

function computeFormatBits(mask: number): number {
  // ECC Level M = 00
  const data = (0b00 << 3) | (mask & 7);
  let rem = data << 10;
  for (let i = 14; i >= 10; i--) {
    if ((rem >>> i) & 1) {
      rem ^= 0x537 << (i - 10);
    }
  }
  return ((data << 10) | rem) ^ 0x5412;
}

function computeVersionBits(version: number): number {
  let rem = version << 12;
  for (let i = 17; i >= 12; i--) {
    if ((rem >>> i) & 1) {
      rem ^= 0x1f25 << (i - 12);
    }
  }
  return (version << 12) | rem;
}

function setFunc(
  modules: Uint8Array,
  isFunc: Uint8Array,
  size: number,
  r: number,
  c: number,
  dark: boolean
): void {
  if (r < 0 || c < 0 || r >= size || c >= size) return;
  const idx = r * size + c;
  modules[idx] = dark ? 1 : 0;
  isFunc[idx] = 1;
}

function placeFinder(
  modules: Uint8Array,
  isFunc: Uint8Array,
  size: number,
  top: number,
  left: number
): void {
  for (let dr = -1; dr <= 7; dr++) {
    for (let dc = -1; dc <= 7; dc++) {
      const r = top + dr;
      const c = left + dc;
      if (r < 0 || c < 0 || r >= size || c >= size) continue;
      const inSep = dr === -1 || dr === 7 || dc === -1 || dc === 7;
      const dist = Math.max(Math.abs(dr - 3), Math.abs(dc - 3));
      const dark = !inSep && (dist === 0 || dist === 1 || dist === 3);
      setFunc(modules, isFunc, size, r, c, dark);
    }
  }
}

function placeAlignment(
  modules: Uint8Array,
  isFunc: Uint8Array,
  size: number,
  cr: number,
  cc: number
): void {
  for (let dr = -2; dr <= 2; dr++) {
    for (let dc = -2; dc <= 2; dc++) {
      const dist = Math.max(Math.abs(dr), Math.abs(dc));
      setFunc(modules, isFunc, size, cr + dr, cc + dc, dist !== 1);
    }
  }
}

function writeFormatInfo(
  modules: Uint8Array,
  isFunc: Uint8Array,
  size: number,
  mask: number
): void {
  const bits = computeFormatBits(mask);

  // Copy 1: around top-left finder (bit 14 at (8,0) down to bit 0 at (0,8))
  const tlCoords: ReadonlyArray<readonly [number, number]> = [
    [8, 0],
    [8, 1],
    [8, 2],
    [8, 3],
    [8, 4],
    [8, 5],
    [8, 7],
    [8, 8],
    [7, 8],
    [5, 8],
    [4, 8],
    [3, 8],
    [2, 8],
    [1, 8],
    [0, 8],
  ];
  for (let i = 0; i < 15; i++) {
    const dark = ((bits >>> (14 - i)) & 1) !== 0;
    setFunc(modules, isFunc, size, tlCoords[i][0], tlCoords[i][1], dark);
  }

  // Copy 2: bottom-left vertical (bits 14..8) & top-right horizontal (bits 7..0)
  for (let i = 0; i < 7; i++) {
    const dark = ((bits >>> (14 - i)) & 1) !== 0;
    setFunc(modules, isFunc, size, size - 1 - i, 8, dark);
  }
  for (let i = 0; i < 8; i++) {
    const dark = ((bits >>> (7 - i)) & 1) !== 0;
    setFunc(modules, isFunc, size, 8, size - 8 + i, dark);
  }

  // Fixed dark module
  setFunc(modules, isFunc, size, size - 8, 8, true);
}

function writeVersionInfo(
  modules: Uint8Array,
  isFunc: Uint8Array,
  size: number,
  version: number
): void {
  if (version < 7) return;
  const bits = computeVersionBits(version);
  for (let i = 0; i < 18; i++) {
    const dark = ((bits >>> i) & 1) !== 0;
    const a = size - 11 + (i % 3);
    const b = Math.floor(i / 3);
    setFunc(modules, isFunc, size, a, b, dark);
    setFunc(modules, isFunc, size, b, a, dark);
  }
}

function maskBit(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0:
      return (r + c) % 2 === 0;
    case 1:
      return r % 2 === 0;
    case 2:
      return c % 3 === 0;
    case 3:
      return (r + c) % 3 === 0;
    case 4:
      return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0;
    case 5:
      return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6:
      return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0;
    case 7:
      return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0;
    default:
      return false;
  }
}

function scorePenalty(modules: Uint8Array, size: number): number {
  let penalty = 0;

  // N1: adjacent same-color runs >= 5 (rows + cols)
  for (let r = 0; r < size; r++) {
    let runColor = modules[r * size];
    let runLen = 1;
    for (let c = 1; c < size; c++) {
      const v = modules[r * size + c];
      if (v === runColor) {
        runLen++;
      } else {
        if (runLen >= 5) penalty += 3 + (runLen - 5);
        runColor = v;
        runLen = 1;
      }
    }
    if (runLen >= 5) penalty += 3 + (runLen - 5);
  }

  for (let c = 0; c < size; c++) {
    let runColor = modules[c];
    let runLen = 1;
    for (let r = 1; r < size; r++) {
      const v = modules[r * size + c];
      if (v === runColor) {
        runLen++;
      } else {
        if (runLen >= 5) penalty += 3 + (runLen - 5);
        runColor = v;
        runLen = 1;
      }
    }
    if (runLen >= 5) penalty += 3 + (runLen - 5);
  }

  // N2: 2x2 same-color blocks
  for (let r = 0; r < size - 1; r++) {
    const row = r * size;
    const next = row + size;
    for (let c = 0; c < size - 1; c++) {
      const v = modules[row + c];
      if (v === modules[row + c + 1] && v === modules[next + c] && v === modules[next + c + 1]) {
        penalty += 3;
      }
    }
  }

  // N3: finder-like 1:1:3:1:1 patterns with 4 light modules on either side
  for (let r = 0; r < size; r++) {
    const row = r * size;
    for (let c = 0; c <= size - 11; c++) {
      if (
        (modules[row + c] === 1 &&
          modules[row + c + 1] === 0 &&
          modules[row + c + 2] === 1 &&
          modules[row + c + 3] === 1 &&
          modules[row + c + 4] === 1 &&
          modules[row + c + 5] === 0 &&
          modules[row + c + 6] === 1 &&
          modules[row + c + 7] === 0 &&
          modules[row + c + 8] === 0 &&
          modules[row + c + 9] === 0 &&
          modules[row + c + 10] === 0) ||
        (modules[row + c] === 0 &&
          modules[row + c + 1] === 0 &&
          modules[row + c + 2] === 0 &&
          modules[row + c + 3] === 0 &&
          modules[row + c + 4] === 1 &&
          modules[row + c + 5] === 0 &&
          modules[row + c + 6] === 1 &&
          modules[row + c + 7] === 1 &&
          modules[row + c + 8] === 1 &&
          modules[row + c + 9] === 0 &&
          modules[row + c + 10] === 1)
      ) {
        penalty += 40;
      }
    }
  }

  for (let c = 0; c < size; c++) {
    for (let r = 0; r <= size - 11; r++) {
      if (
        (modules[r * size + c] === 1 &&
          modules[(r + 1) * size + c] === 0 &&
          modules[(r + 2) * size + c] === 1 &&
          modules[(r + 3) * size + c] === 1 &&
          modules[(r + 4) * size + c] === 1 &&
          modules[(r + 5) * size + c] === 0 &&
          modules[(r + 6) * size + c] === 1 &&
          modules[(r + 7) * size + c] === 0 &&
          modules[(r + 8) * size + c] === 0 &&
          modules[(r + 9) * size + c] === 0 &&
          modules[(r + 10) * size + c] === 0) ||
        (modules[r * size + c] === 0 &&
          modules[(r + 1) * size + c] === 0 &&
          modules[(r + 2) * size + c] === 0 &&
          modules[(r + 3) * size + c] === 0 &&
          modules[(r + 4) * size + c] === 1 &&
          modules[(r + 5) * size + c] === 0 &&
          modules[(r + 6) * size + c] === 1 &&
          modules[(r + 7) * size + c] === 1 &&
          modules[(r + 8) * size + c] === 1 &&
          modules[(r + 9) * size + c] === 0 &&
          modules[(r + 10) * size + c] === 1)
      ) {
        penalty += 40;
      }
    }
  }

  // N4: dark module balance around 50%
  let darkCount = 0;
  for (let i = 0; i < modules.length; i++) {
    darkCount += modules[i];
  }
  const total = size * size;
  const k = Math.floor(Math.abs(darkCount * 20 - total * 10) / total);
  penalty += k * 10;

  return penalty;
}

export function encodeQrMatrix(text: string): QrMatrix | null {
  if (!text) return null;
  const bytes = utf8Encoder.encode(text);
  const version = selectVersion(bytes.length);
  if (version < 1) return null;

  const size = 17 + version * 4;
  const dataCW = encodeDataCodewords(bytes, version);
  const finalCW = buildFinalCodewords(dataCW, version);

  const base = new Uint8Array(size * size);
  const isFunc = new Uint8Array(size * size);

  // Timing patterns
  for (let i = 0; i < size; i++) {
    setFunc(base, isFunc, size, 6, i, (i & 1) === 0);
    setFunc(base, isFunc, size, i, 6, (i & 1) === 0);
  }

  // 3 Finder patterns + separators
  placeFinder(base, isFunc, size, 0, 0);
  placeFinder(base, isFunc, size, 0, size - 7);
  placeFinder(base, isFunc, size, size - 7, 0);

  // Alignment patterns
  const centers = ALIGNMENT_CENTERS[version];
  for (let i = 0; i < centers.length; i++) {
    for (let j = 0; j < centers.length; j++) {
      const isTL = i === 0 && j === 0;
      const isTR = i === 0 && j === centers.length - 1;
      const isBL = i === centers.length - 1 && j === 0;
      if (!isTL && !isTR && !isBL) {
        placeAlignment(base, isFunc, size, centers[i], centers[j]);
      }
    }
  }

  // Reserve format & version areas before zigzag data placement
  writeFormatInfo(base, isFunc, size, 0);
  writeVersionInfo(base, isFunc, size, version);

  // Zigzag data placement (MSB first)
  let bitIdx = 0;
  const totalBits = finalCW.length * 8;
  let upward = true;
  for (let col = size - 1; col >= 1; col -= 2) {
    if (col === 6) col--;
    for (let step = 0; step < size; step++) {
      const r = upward ? size - 1 - step : step;
      for (let dc = 0; dc < 2; dc++) {
        const c = col - dc;
        const idx = r * size + c;
        if (isFunc[idx]) continue;
        let dark = false;
        if (bitIdx < totalBits) {
          dark = ((finalCW[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) !== 0;
          bitIdx++;
        }
        base[idx] = dark ? 1 : 0;
      }
    }
    upward = !upward;
  }

  // Evaluate all 8 masks and keep the lowest-penalty matrix
  let bestPenalty = Number.POSITIVE_INFINITY;
  let bestModules: Uint8Array = base;

  for (let mask = 0; mask < 8; mask++) {
    const cand = base.slice();
    for (let r = 0; r < size; r++) {
      const row = r * size;
      for (let c = 0; c < size; c++) {
        if (!isFunc[row + c] && maskBit(mask, r, c)) {
          cand[row + c] ^= 1;
        }
      }
    }
    writeFormatInfo(cand, isFunc, size, mask);
    const p = scorePenalty(cand, size);
    if (p < bestPenalty) {
      bestPenalty = p;
      bestModules = cand;
    }
  }

  return { version, size, modules: bestModules };
}

function isInsideFinder(r: number, c: number, size: number): boolean {
  if (r < 7 && c < 7) return true;
  if (r < 7 && c >= size - 7) return true;
  if (r >= size - 7 && c < 7) return true;
  return false;
}

export function buildQrSvgModel(text: string): QrSvgModel | null {
  const qr = encodeQrMatrix(text);
  if (!qr) return null;

  const q = 4; // Mandatory 4-module quiet zone
  const { size, modules, version } = qr;
  const parts: string[] = [];

  for (let r = 0; r < size; r++) {
    const rowOffset = r * size;
    let c = 0;
    while (c < size) {
      if (modules[rowOffset + c] === 0 || isInsideFinder(r, c, size)) {
        c++;
        continue;
      }
      // Run-length coalesce horizontally adjacent dark modules for ultra-compact crisp SVG path
      const start = c;
      while (c < size && modules[rowOffset + c] === 1 && !isInsideFinder(r, c, size)) {
        c++;
      }
      const w = c - start;
      parts.push(`M${start + q} ${r + q}h${w}v1h-${w}z`);
    }
  }

  return {
    version,
    size,
    viewBoxSize: size + q * 2,
    dataPath: parts.join(''),
    finders: [
      { x: q, y: q },
      { x: size - 7 + q, y: q },
      { x: q, y: size - 7 + q },
    ],
  };
}
