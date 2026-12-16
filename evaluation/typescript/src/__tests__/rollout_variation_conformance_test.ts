import test from 'ava';
import * as fs from 'fs';
import * as path from 'path';
import { StrategyEvaluator } from '../strategyEvaluator';
import { Strategy } from '../proto/feature/strategy_pb';
import { Variation } from '../proto/feature/variation_pb';
import { createRolloutStrategy, createStrategy } from '../modelFactory';

// Shared with evaluation/go. See evaluation/testdata/rollout_variation_conformance.json.
// The strategy is an even split with no audience, so the served variation is
// the hash of "{featureId}-{userId}-{samplingSeed}".
interface ConformanceVariation {
  id: string;
  weight: number;
}

interface ConformanceCase {
  desc: string;
  featureId: string;
  samplingSeed: string;
  userId: string;
  expected: string;
}

interface ConformanceFixture {
  variations: ConformanceVariation[];
  cases: ConformanceCase[];
}

function loadFixture(): ConformanceFixture {
  const candidates = [
    path.join(__dirname, '../../../testdata/rollout_variation_conformance.json'),
    path.join(__dirname, '../../testdata/rollout_variation_conformance.json'),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return JSON.parse(fs.readFileSync(candidate, 'utf-8'));
    }
  }
  throw new Error('rollout_variation_conformance.json not found');
}

const fixture = loadFixture();

function toVariation(id: string): Variation {
  const variation = new Variation();
  variation.setId(id);
  return variation;
}

const strategy = createStrategy({
  type: Strategy.Type.ROLLOUT,
  rolloutStrategy: createRolloutStrategy({
    variations: fixture.variations.map((variation) => ({
      variation: variation.id,
      weight: variation.weight,
    })),
  }),
});
const variations = fixture.variations.map((variation) => toVariation(variation.id));

test('rollout variation conformance: the fixture expects more than one variation', (t) => {
  const expected = new Set(fixture.cases.map((tc) => tc.expected));
  t.true(expected.size >= 2);
});

fixture.cases.forEach((tc) => {
  test(`rollout variation conformance: ${tc.desc}`, (t) => {
    const served = new StrategyEvaluator().evaluate(
      strategy,
      tc.userId,
      variations,
      tc.featureId,
      tc.samplingSeed,
    );
    t.is(served.getId(), tc.expected);
  });
});
