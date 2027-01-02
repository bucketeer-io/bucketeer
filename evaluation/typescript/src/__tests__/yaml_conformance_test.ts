import test from 'ava';
import * as fs from 'fs';
import * as path from 'path';
import { Evaluator } from '../evaluation';
import { createFeature, createUser } from '../modelFactory';
import { Feature } from '../proto/feature/feature_pb';
import { Strategy } from '../proto/feature/strategy_pb';

// Shared with evaluation/go. See evaluation/testdata/yaml_conformance.json.
// The expected JSON values are the ones the Go evaluator produces, so both
// implementations convert YAML variations the same way.
interface YAMLConformanceCase {
  desc: string;
  yaml: string;
  expected: unknown;
}

interface YAMLConformanceFixture {
  cases: YAMLConformanceCase[];
}

function loadFixture(): YAMLConformanceFixture {
  const candidates = [
    path.join(__dirname, '../../../testdata/yaml_conformance.json'),
    path.join(__dirname, '../../testdata/yaml_conformance.json'),
  ];
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return JSON.parse(fs.readFileSync(candidate, 'utf-8'));
    }
  }
  throw new Error('yaml_conformance.json not found');
}

function makeYAMLFeature(yamlValue: string): Feature {
  return createFeature({
    id: 'yaml-conformance-feature',
    name: 'YAML Conformance Feature',
    version: 1,
    enabled: true,
    createdAt: 1,
    updatedAt: 1,
    variationType: Feature.VariationType.YAML,
    variations: [
      {
        id: 'yaml-var',
        value: yamlValue,
        name: 'YAML Variation',
        description: '',
      },
    ],
    targets: [],
    rules: [],
    defaultStrategy: {
      type: Strategy.Type.FIXED,
      variation: 'yaml-var',
    },
    prerequisitesList: [],
  });
}

const fixture = loadFixture();
const user = createUser('user-1', {});

fixture.cases.forEach((tc) => {
  test(`yaml conformance: ${tc.desc}`, async (t) => {
    const evaluator = new Evaluator();
    const feature = makeYAMLFeature(tc.yaml);
    const result = await evaluator.evaluateFeatures([feature], user, new Map(), null, '');
    const evaluations = result.getEvaluationsList();
    t.is(evaluations.length, 1);
    const evaluation = evaluations[0];
    t.truthy(evaluation);
    if (!evaluation) return;

    const raw = evaluation.getVariationValue();
    t.is(typeof raw, 'string');
    t.deepEqual(JSON.parse(raw), tc.expected);
    t.is(evaluation.getVariation()?.getValue(), raw);
  });
});

test('yaml conformance: evaluateFeaturesByEvaluatedAt matches evaluateFeatures', (t) => {
  const evaluator = new Evaluator();
  const feature = makeYAMLFeature('enabled: no\nlaunchDate: 2026-12-25');
  const result = evaluator.evaluateFeaturesByEvaluatedAt(
    [feature],
    user,
    new Map(),
    null,
    '',
    0,
    false,
    '',
  );
  const evaluation = result.getEvaluationsList()[0];
  t.truthy(evaluation);
  if (!evaluation) return;
  t.deepEqual(JSON.parse(evaluation.getVariationValue()), {
    enabled: false,
    launchDate: '2026-12-25',
  });
});
