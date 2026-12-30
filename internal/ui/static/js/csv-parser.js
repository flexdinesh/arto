const blockWords = 16;
const fieldStart = 0;
const unquoted = 1;
const quoted = 2;
const afterQuote = 3;
const afterCR = 4;

function countBits(word) {
  word -= (word >>> 1) & 0x55555555;
  word = (word & 0x33333333) + ((word >>> 2) & 0x33333333);
  return Math.imul((word + (word >>> 4)) & 0x0f0f0f0f, 0x01010101) >>> 24;
}

// One bit per possible position. A count every 512 bits supports both
// indexing by ordinal and counting the boundaries before a position.
export class CSVBoundaries {
  constructor(capacity) {
    this.words = new Uint32Array(Math.ceil(capacity / 32));
    this.count = 0;
  }

  add(position) {
    this.words[position >>> 5] |= 1 << (position & 31);
    this.count++;
  }

  finish() {
    const blocks = Math.ceil(this.words.length / blockWords);
    this.prefix = new Uint32Array(blocks + 1);
    let count = 0;
    for (let i = 0; i < this.words.length; i++) {
      if (i % blockWords === 0) this.prefix[i / blockWords] = count;
      count += countBits(this.words[i]);
    }
    this.prefix[blocks] = count;
  }

  rank(position) {
    const index = position >>> 5;
    const block = Math.floor(index / blockWords);
    let count = this.prefix[block];
    for (let i = block * blockWords; i < index; i++) count += countBits(this.words[i]);
    const bits = position & 31;
    if (bits) count += countBits(this.words[index] & (0xffffffff >>> (32 - bits)));
    return count;
  }

  select(ordinal) {
    let low = 0;
    let high = this.prefix.length - 1;
    while (high - low > 1) {
      const middle = (low + high) >>> 1;
      if (this.prefix[middle] <= ordinal) low = middle;
      else high = middle;
    }
    ordinal -= this.prefix[low];
    for (let i = low * blockWords; i < high * blockWords; i++) {
      let word = this.words[i];
      const count = countBits(word);
      if (ordinal >= count) {
        ordinal -= count;
        continue;
      }
      if (count === 32) return i * 32 + ordinal;
      while (ordinal-- > 0) word &= word - 1;
      return i * 32 + 31 - Math.clz32(word & -word);
    }
    throw new RangeError("CSV boundary out of range");
  }

  next(position) {
    let index = position >>> 5;
    let word = this.words[index] & (0xffffffff << (position & 31));
    while (!word && index + 1 < this.words.length) word = this.words[++index];
    return word ? index * 32 + 31 - Math.clz32(word & -word) : -1;
  }
}

export class CSVParseError extends Error {
  constructor(code, line, record, field) {
    super(code);
    Object.assign(this, { code, line, record, field });
  }
}

// The packed keys hold exact decoded UTF-8, using the forbidden NUL byte as
// a cell separator. Each input byte yields at most one key byte, with at most
// one extra separator at EOF. CSV syntax and original line endings between
// records are discarded here. Quoted line endings within cells are retained.
export class CSVParser {
  constructor(size) {
    this.keys = new Uint8Array(size + 1);
    this.cells = new CSVBoundaries(size + 1);
    this.records = new CSVBoundaries(size + 1);
    this.decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
    this.at = 0;
    this.maxColumns = 0;
    this.line = 1;
    this.field = 1;
    this.state = fieldStart;
    this.quotedCR = false;
    this.bom = 0;
    this.bomDone = false;
  }

  fail(code) {
    throw new CSVParseError(code, this.line, this.records.count + 1, this.field);
  }

  closeCell(recordEnd) {
    this.cells.add(this.at);
    if (recordEnd) {
      this.records.add(this.at);
      this.maxColumns = Math.max(this.maxColumns, this.field);
      this.field = 1;
    } else {
      this.field++;
    }
    this.at++;
    this.state = fieldStart;
  }

  take(byte) {
    if (!byte) this.fail("nul_byte");
    if (this.state === quoted) {
      if (byte === 34) {
        this.state = afterQuote;
      } else {
        this.keys[this.at++] = byte;
        if (byte === 13 || (byte === 10 && !this.quotedCR)) this.line++;
      }
      this.quotedCR = byte === 13;
      return;
    }
    if (this.state === afterCR) {
      if (byte !== 10) this.fail("csv_newline");
      this.closeCell(true);
      this.line++;
      return;
    }
    if (byte === 34) {
      if (this.state === unquoted) this.fail("csv_quote");
      if (this.state === afterQuote) this.keys[this.at++] = byte;
      this.state = quoted;
    } else if (byte === 44) {
      this.closeCell(false);
    } else if (byte === 10) {
      this.closeCell(true);
      this.line++;
    } else if (byte === 13) {
      this.state = afterCR;
    } else {
      if (this.state === afterQuote) this.fail("csv_quote");
      this.keys[this.at++] = byte;
      this.state = unquoted;
    }
  }

  push(bytes) {
    let start = 0;
    if (!this.bomDone) {
      const marker = [0xef, 0xbb, 0xbf];
      while (start < bytes.length && bytes[start] === marker[this.bom]) {
        start++;
        if (++this.bom === marker.length) {
          this.bomDone = true;
          break;
        }
      }
      if (!this.bomDone && start < bytes.length) {
        this.bomDone = true;
        for (let i = 0; i < this.bom; i++) this.take(marker[i]);
      }
    }
    // Only validation uses a temporary decoded range. The cell store and
    // search keys remain UTF-8 throughout the worker.
    try {
      this.decoder.decode(bytes, { stream: true });
    } catch {
      this.fail("invalid_utf8");
    }
    for (let i = start; i < bytes.length; i++) this.take(bytes[i]);
  }

  finish() {
    try {
      this.decoder.decode();
    } catch {
      this.fail("invalid_utf8");
    }
    if (this.state === quoted) this.fail("csv_unclosed_quote");
    if (this.state === afterCR) this.fail("csv_newline");
    if (this.state !== fieldStart || this.field > 1) this.closeCell(true);
    if (!this.records.count) this.fail("csv_empty");
    this.cells.finish();
    this.records.finish();
  }
}

function utf8Point(bytes, start) {
  const a = bytes[start];
  if (a < 0x80) return a;
  const b = bytes[start + 1] & 63;
  if (a < 0xe0) return ((a & 31) << 6) | b;
  const c = bytes[start + 2] & 63;
  if (a < 0xf0) return ((a & 15) << 12) | (b << 6) | c;
  return ((a & 7) << 18) | (b << 12) | (c << 6) | (bytes[start + 3] & 63);
}

// Include ASCII and fullwidth formula operators and tab/CR/LF. Treat them
// conservatively after leading Unicode whitespace too.
export function formulaRisk(bytes, start, end) {
  for (let at = start; at < end;) {
    const point = utf8Point(bytes, at);
    if (point === 61 || point === 43 || point === 45 || point === 64 ||
        point === 9 || point === 13 || point === 10 || point === 0xff1d ||
        point === 0xff0b || point === 0xff0d || point === 0xff20) return true;
    const space = point === 32 || point === 11 || point === 12 || point === 0x85 ||
      point === 0xa0 || point === 0x1680 || (point >= 0x2000 && point <= 0x200a) ||
      point === 0x2028 || point === 0x2029 || point === 0x202f || point === 0x205f ||
      point === 0x3000 || point === 0xfeff;
    if (!space) return false;
    at += point < 0x80 ? 1 : point < 0x800 ? 2 : point < 0x10000 ? 3 : 4;
  }
  return false;
}
