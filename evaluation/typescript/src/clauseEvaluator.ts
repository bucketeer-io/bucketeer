import { Clause } from './proto/feature/clause_pb';
import { Segment, SegmentUser } from './proto/feature/segment_pb';
import { User } from './proto/user/user_pb';
import { SegmentEvaluator } from './segmentEvaluator';
import { DependencyEvaluator } from './dependencyEvaluator';
import * as semver from 'semver';
//
class ClauseEvaluator {
  private segmentEvaluator: SegmentEvaluator;
  private dependencyEvaluator: DependencyEvaluator;

  constructor() {
    this.segmentEvaluator = new SegmentEvaluator();
    this.dependencyEvaluator = new DependencyEvaluator();
  }

  evaluate(
    targetValue: string,
    clause: Clause,
    user: User,
    segmentUsers: SegmentUser[],
    segments: Map<string, Segment> | null,
    flagVariations: { [key: string]: string } | null,
  ): boolean {
    try {
      switch (clause.getOperator()) {
        case Clause.Operator.EQUALS:
          return this.equals(targetValue, clause.getValuesList());
        case Clause.Operator.IN:
          return this.in(targetValue, clause.getValuesList());
        case Clause.Operator.STARTS_WITH:
          return this.startsWith(targetValue, clause.getValuesList());
        case Clause.Operator.ENDS_WITH:
          return this.endsWith(targetValue, clause.getValuesList());
        case Clause.Operator.SEGMENT:
          return this.segmentEvaluator.evaluate(
            clause.getValuesList(),
            user,
            segments,
            segmentUsers,
          );
        case Clause.Operator.GREATER:
          return this.greater(targetValue, clause.getValuesList());
        case Clause.Operator.GREATER_OR_EQUAL:
          return this.greaterOrEqual(targetValue, clause.getValuesList());
        case Clause.Operator.LESS:
          return this.less(targetValue, clause.getValuesList());
        case Clause.Operator.LESS_OR_EQUAL:
          return this.lessOrEqual(targetValue, clause.getValuesList());
        case Clause.Operator.BEFORE:
          return this.before(targetValue, clause.getValuesList());
        case Clause.Operator.AFTER:
          return this.after(targetValue, clause.getValuesList());
        case Clause.Operator.FEATURE_FLAG:
          // flagVariations is null when evaluating segment rules:
          // fail closed instead of throwing an error.
          if (flagVariations === null) {
            return false;
          }
          return this.dependencyEvaluator.evaluate(
            clause.getAttribute(),
            clause.getValuesList(),
            flagVariations,
          );
        case Clause.Operator.PARTIALLY_MATCH:
          return this.partiallyMatches(targetValue, clause.getValuesList());
        case Clause.Operator.NOT_EQUALS:
          return !this.equals(targetValue, clause.getValuesList());
        default:
          return false;
      }
    } catch (error) {
      console.error('Error evaluating clause:', error);
      throw error;
    }
  }

  private equals(targetValue: string, values: string[]): boolean {
    // First try semver comparison (with v-prefix normalization via semver.valid)
    const semverTarget = semver.valid(targetValue);
    if (semverTarget) {
      const semverValues = values
        .map((v) => semver.valid(v))
        .filter((v): v is string => v !== null);
      // Target parsed as semver; if no values parsed or none matched, return false
      // (consistent with greaterOrEqual, greater, less, lessOrEqual behavior)
      return semverValues.some((value) => semver.eq(semverTarget, value));
    }
    // Fall back to exact string comparison only when target fails to parse as semver
    return values.includes(targetValue);
  }

  private partiallyMatches(targetValue: string, values: string[]): boolean {
    return values.some((value) => targetValue.includes(value));
  }

  private in(targetValue: string, values: string[]): boolean {
    // First try semver comparison (with v-prefix normalization via semver.valid)
    const semverTarget = semver.valid(targetValue);
    if (semverTarget) {
      const semverValues = values
        .map((v) => semver.valid(v))
        .filter((v): v is string => v !== null);
      // Target parsed as semver; if no values parsed or none matched, return false
      // (consistent with greaterOrEqual, greater, less, lessOrEqual behavior)
      return semverValues.some((value) => semver.eq(semverTarget, value));
    }
    // Fall back to exact string comparison only when target fails to parse as semver
    return values.includes(targetValue);
  }

  private startsWith(targetValue: string, values: string[]): boolean {
    return values.some((value) => targetValue.startsWith(value));
  }

  private endsWith(targetValue: string, values: string[]): boolean {
    return values.some((value) => targetValue.endsWith(value));
  }

  private greater(targetValue: string, values: string[]): boolean {
    const floatTarget = validateAndParseFloat(targetValue);
    const floatValues = values.map(validateAndParseFloat).filter((value) => !isNaN(value));

    if (!isNaN(floatTarget)) {
      if (floatValues.length == 0) {
        return false;
      }
      return floatValues.some((value) => floatTarget > value);
    }

    const semverTarget = semver.valid(targetValue);
    if (semverTarget) {
      return values.some((value) => {
        if (semver.valid(value)) {
          return semver.gt(semverTarget, value);
        }
        return false;
      });
    }

    return values.some((value) => targetValue > value);
  }

  private greaterOrEqual(targetValue: string, values: string[]): boolean {
    const floatTarget = validateAndParseFloat(targetValue);
    const floatValues = values.map(validateAndParseFloat).filter((value) => !isNaN(value));

    if (!isNaN(floatTarget)) {
      if (floatValues.length == 0) {
        return false;
      }
      return floatValues.some((value) => floatTarget >= value);
    }

    const semverTarget = semver.valid(targetValue);
    if (semverTarget) {
      return values.some((value) => {
        if (semver.valid(value)) {
          return semver.gte(semverTarget, value);
        }
        return false;
      });
    }

    return values.some((value) => targetValue >= value);
  }

  private less(targetValue: string, values: string[]): boolean {
    const floatTarget = validateAndParseFloat(targetValue);
    const floatValues = values.map(validateAndParseFloat).filter((value) => !isNaN(value));

    if (!isNaN(floatTarget)) {
      if (floatValues.length == 0) {
        return false;
      }
      return floatValues.some((value) => floatTarget < value);
    }

    const semverTarget = semver.valid(targetValue);
    if (semverTarget) {
      return values.some((value) => {
        if (semver.valid(value)) {
          return semver.lt(semverTarget, value);
        }
        return false;
      });
    }

    return values.some((value) => targetValue < value);
  }

  private lessOrEqual(targetValue: string, values: string[]): boolean {
    const floatTarget = validateAndParseFloat(targetValue);
    const floatValues = values.map(validateAndParseFloat).filter((value) => !isNaN(value));

    if (!isNaN(floatTarget)) {
      if (floatValues.length == 0) {
        return false;
      }
      return floatValues.some((value) => floatTarget <= value);
    }

    const semverTarget = semver.valid(targetValue);
    if (semverTarget) {
      return values.some((value) => {
        if (semver.valid(value)) {
          return semver.lte(semverTarget, value);
        }
        return false;
      });
    }

    return values.some((value) => targetValue <= value);
  }

  private before(targetValue: string, values: string[]): boolean {
    const intTarget = parseInt64(targetValue);
    if (intTarget === null) {
      return false;
    }
    return values.some((value) => {
      const intValue = parseInt64(value);
      return intValue !== null && intTarget < intValue;
    });
  }

  private after(targetValue: string, values: string[]): boolean {
    const intTarget = parseInt64(targetValue);
    if (intTarget === null) {
      return false;
    }
    return values.some((value) => {
      const intValue = parseInt64(value);
      return intValue !== null && intTarget > intValue;
    });
  }
}

const INT64_MIN = BigInt('-9223372036854775808');
const INT64_MAX = BigInt('9223372036854775807');
// The longest int64 has 19 digits.
const INT64_MAX_DIGITS = 19;

// Reads a base-10 int64 the way strconv.ParseInt(input, 10, 64) does in the Go
// evaluator: an optional sign followed by digits only. Anything else, and any
// value outside the int64 range, is null.
function parseInt64(input: string): bigint | null {
  if (!/^[+-]?\d+$/.test(input)) {
    return null;
  }
  // Drop the sign and the leading zeros, so a value with too many digits to be
  // an int64 is rejected without parsing it.
  const digits = input.replace(/^[+-]?0*(?=\d)/, '');
  if (digits.length > INT64_MAX_DIGITS) {
    return null;
  }
  const result = BigInt(input.startsWith('-') ? `-${digits}` : digits);
  return result < INT64_MIN || result > INT64_MAX ? null : result;
}

function isNumericString(input: string): boolean {
  return /^-?\d*\.?\d+$/.test(input);
}

function validateAndParseFloat(input: string): number {
  // Check if the string is a valid number using regex
  if (!isNumericString(input)) {
    // Will not allow a string like `1a`, `0b`
    return NaN;
  }

  // Parse the string to float
  const result = parseFloat(input);

  // A digits-only string can still be too large for a float64, and parseFloat
  // then returns Infinity. strconv.ParseFloat rejects such a string in the Go
  // evaluator, so it is not a number here either.
  return Number.isFinite(result) ? result : NaN;
}

export { ClauseEvaluator };
