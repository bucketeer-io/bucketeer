import test from 'ava';
import { Bucketeer } from '../../bucketeer';

test('murmur128 should return correct high and low values', (t) => {
  const bucketeer = new Bucketeer();
  const input = 'fid-uid-sampling-seed';

  // Accessing the private method using TypeScript casting
  const { high, low } = (bucketeer as any).murmur128(input);

  t.is(high.toString(), BigInt('2548757552806388169').toString());
  t.is(low.toString(), BigInt('9787172855444729749').toString());
});

// These inputs are outside ASCII. The expected halves are murmur3.Sum128 of
// the UTF-8 bytes, which is what evaluation/go returns.
const utf8MurmurCases: Array<{ input: string; high: string; low: string }> = [
  {
    input: 'traffic-f-jürgen-seed',
    high: '8489861920597632547',
    low: '17619438918743361311',
  },
  {
    input: 'ユーザー',
    high: '16862374911580954794',
    low: '10492203070084648457',
  },
  {
    // U+1F600 is a surrogate pair in UTF-16 and four UTF-8 bytes.
    input: '😀',
    high: '1544085228167910492',
    low: '2967318274647327930',
  },
  {
    input: 'user-ü-123',
    high: '16199304981755281750',
    low: '13593201145518382493',
  },
];

test('murmur128 hashes the UTF-8 bytes of text outside ASCII', (t) => {
  const bucketeer = new Bucketeer();
  utf8MurmurCases.forEach(({ input, high, low }) => {
    const actual = (bucketeer as any).murmur128(input);
    t.is(actual.high.toString(), high, input);
    t.is(actual.low.toString(), low, input);
  });
});

test('toFloat64 should return correct normalized value', (t) => {
  const bucketeer = new Bucketeer();
  const high = BigInt('2548757552806388169');
  const low = BigInt('9787172855444729749');

  // Accessing the private method
  const normalized = (bucketeer as any).toFloat64(high, low);

  t.is(normalized, 0.1381684237945762);
});
