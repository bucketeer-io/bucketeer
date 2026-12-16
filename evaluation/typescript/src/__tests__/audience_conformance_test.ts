import test from 'ava';
import * as fs from 'fs';
import * as path from 'path';
import { isInAudience, StrategyEvaluator } from '../strategyEvaluator';
import { Audience, RolloutStrategy, Strategy } from '../proto/feature/strategy_pb';
import { Variation } from '../proto/feature/variation_pb';
import { createRolloutStrategy, createStrategy } from '../modelFactory';

// Shared with evaluation/go. See evaluation/testdata/audience_conformance.json.
interface ConformanceCase {
  desc: string;
  featureId: string;
  samplingSeed: string;
  userId: string;
  // The percentage of the audience. A case without it has a rollout strategy
  // without an audience.
  percentage?: number;
  expected: boolean;
}

interface ConformanceFixture {
  cases: ConformanceCase[];
}

const VARIATION_A = 'variation-a';
const VARIATION_B = 'variation-b';
const VARIATION_DEFAULT = 'variation-default';

function loadFixture(): ConformanceFixture {
  const candidates = [
    path.join(__dirname, '../../../testdata/audience_conformance.json'),
    path.join(__dirname, '../../testdata/audience_conformance.json'),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return JSON.parse(fs.readFileSync(candidate, 'utf-8'));
    }
  }
  throw new Error('audience_conformance.json not found');
}

// The strategy splits the audience between two variations, and serves a third
// one to the users outside the audience, so that the variation served tells on
// which side of the gate the evaluator put the user.
function toStrategy(tc: ConformanceCase): RolloutStrategy {
  const strategy = createRolloutStrategy({
    variations: [
      { variation: VARIATION_A, weight: 50000 },
      { variation: VARIATION_B, weight: 50000 },
    ],
  });
  if (tc.percentage !== undefined) {
    const audience = new Audience();
    audience.setPercentage(tc.percentage);
    audience.setDefaultVariation(VARIATION_DEFAULT);
    strategy.setAudience(audience);
  }
  return strategy;
}

function toVariation(id: string): Variation {
  const variation = new Variation();
  variation.setId(id);
  return variation;
}

const fixture = loadFixture();
const variations = [VARIATION_A, VARIATION_B, VARIATION_DEFAULT].map(toVariation);

test('audience conformance: the fixture has users on both sides of the gate', (t) => {
  t.true(fixture.cases.some((tc) => tc.expected));
  t.true(fixture.cases.some((tc) => !tc.expected));
});

fixture.cases.forEach((tc) => {
  test(`audience conformance: ${tc.desc}`, (t) => {
    const strategy = toStrategy(tc);

    t.is(isInAudience(strategy, tc.featureId, tc.userId, tc.samplingSeed), tc.expected);

    // The evaluator serves by the same gate.
    const served = new StrategyEvaluator().evaluate(
      createStrategy({ type: Strategy.Type.ROLLOUT, rolloutStrategy: strategy }),
      tc.userId,
      variations,
      tc.featureId,
      tc.samplingSeed,
    );
    if (tc.expected) {
      t.true([VARIATION_A, VARIATION_B].includes(served.getId()));
    } else {
      t.is(served.getId(), VARIATION_DEFAULT);
    }
  });
});
