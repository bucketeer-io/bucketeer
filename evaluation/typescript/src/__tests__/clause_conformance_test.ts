import test from 'ava';
import * as fs from 'fs';
import * as path from 'path';
import { Clause } from '../proto/feature/clause_pb';
import { ClauseEvaluator } from '../clauseEvaluator';
import { createUser } from '../modelFactory';

// Shared with evaluation/go. See evaluation/testdata/clause_conformance.json.
// The expected results are the ones the Go evaluator returns, so both
// implementations read the same strings as numbers.
interface ConformanceCase {
  desc: string;
  operator: string;
  targetValue: string;
  values: string[];
  expected: boolean;
}

interface ConformanceFixture {
  cases: ConformanceCase[];
}

function loadFixture(): ConformanceFixture {
  const candidates = [
    path.join(__dirname, '../../../testdata/clause_conformance.json'),
    path.join(__dirname, '../../testdata/clause_conformance.json'),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return JSON.parse(fs.readFileSync(candidate, 'utf-8'));
    }
  }
  throw new Error('clause_conformance.json not found');
}

function toOperator(name: string): Clause.OperatorMap[keyof Clause.OperatorMap] {
  if (!(name in Clause.Operator)) {
    throw new Error(`unknown operator ${name}`);
  }
  return Clause.Operator[name as keyof Clause.OperatorMap];
}

const fixture = loadFixture();
const user = createUser('user-id', null);

test('clause conformance: the fixture expects both results', (t) => {
  const expected = new Set(fixture.cases.map((tc) => tc.expected));
  t.is(expected.size, 2);
});

fixture.cases.forEach((tc) => {
  test(`clause conformance: ${tc.desc}`, (t) => {
    const clause = new Clause();
    clause.setOperator(toOperator(tc.operator));
    clause.setValuesList(tc.values);

    const actual = new ClauseEvaluator().evaluate(tc.targetValue, clause, user, [], null, {});
    t.is(actual, tc.expected);
  });
});
