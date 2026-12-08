import { Bucketeer } from './bucketeer';
import { RolloutStrategy, Strategy } from './proto/feature/strategy_pb';
import { Variation } from './proto/feature/variation_pb';

class StrategyEvaluator {
  evaluate(
    strategy: Strategy,
    userID: string,
    variations: Variation[],
    featureID: string,
    samplingSeed: string,
  ): Variation {
    switch (strategy.getType()) {
      case Strategy.Type.FIXED:
        return this.findVariation(strategy.getFixedStrategy()?.getVariation() || '', variations);
      case Strategy.Type.ROLLOUT:
        const rolloutStrategy = strategy.getRolloutStrategy();
        if (rolloutStrategy !== undefined) {
          const variationID = this.rollout(rolloutStrategy, userID, featureID, samplingSeed);
          return this.findVariation(variationID, variations);
        }
        throw new Error('Missing rollout strategy');
      default:
        throw new Error('Unsupported strategy');
    }
  }

  private rollout(
    strategy: RolloutStrategy,
    userID: string,
    featureID: string,
    samplingSeed: string,
  ): string {
    // A user outside the audience is served the default variation of the audience
    if (!isInAudience(strategy, featureID, userID, samplingSeed)) {
      const defaultVariation = strategy.getAudience()?.getDefaultVariation() ?? '';
      if (defaultVariation === '') {
        throw new Error('Variation not found');
      }
      return defaultVariation;
    }

    const bucketeer = new Bucketeer();
    const input = `${featureID}-${userID}-${samplingSeed}`;
    const bucket = bucketeer.bucket(input);

    let rangeEnd = 0.0;
    for (const variation of strategy.getVariationsList()) {
      rangeEnd += variation.getWeight() / 100000.0;
      if (bucket < rangeEnd) {
        return variation.getVariation();
      }
    }
    throw new Error('Variation not found');
  }

  private findVariation(variationID: string, variations: Variation[]): Variation {
    for (const variation of variations) {
      if (variation.getId() === variationID) {
        return variation;
      }
    }
    throw new Error('Variation not found');
  }
}

// isInAudience matches evaluation/go IsInAudience. It reports whether the user
// is in the audience of the rollout strategy: the share of the users,
// audience.percentage, that the rollout splits between its variations. A user
// outside it is served audience.default_variation.
//
// The audience is a gate only when its percentage is between 1 and 99. A
// strategy without an audience, or with a percentage of 0 or of 100 or more,
// has every user in it.
//
// The user is placed by the hash of "traffic-{featureID}-{userID}-{samplingSeed}".
// That input differs from the one that splits the users between the
// variations, so the two do not depend on each other.
//
// This is the one implementation of the gate. The evaluator serves by it.
function isInAudience(
  strategy: RolloutStrategy,
  featureID: string,
  userID: string,
  samplingSeed: string,
): boolean {
  const percentage = strategy.getAudience()?.getPercentage() ?? 0;
  if (percentage <= 0 || percentage >= 100) {
    return true;
  }
  const bucketeer = new Bucketeer();
  const trafficBucket = bucketeer.bucket(`traffic-${featureID}-${userID}-${samplingSeed}`);
  const trafficThreshold = percentage / 100.0;
  return trafficBucket < trafficThreshold;
}

export { StrategyEvaluator, isInAudience };
