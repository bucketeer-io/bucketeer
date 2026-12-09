import { ReactNode } from 'react';
import { Trans } from 'react-i18next';
import { useQueryFeature } from '@queries/feature-details';
import { useQueryUserSegment } from '@queries/user-segment-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { format } from 'date-fns';
import {
  FeatureRule,
  FeatureRuleClause,
  FeatureRuleClauseOperator
} from '@types';
import { clauseSentenceKey } from 'utils/experiment-enrollment';
import { VariationName } from 'pages/experiments/strategy-summary';

const Chip = ({ children }: { children: ReactNode }) => (
  <span className="inline-block rounded bg-gray-200 px-1.5 mx-0.5 text-gray-700 align-baseline">
    {children}
  </span>
);

const Chips = ({ children }: { children: ReactNode }) => <>{children}</>;

const Sentence = ({
  clause,
  attribute,
  values
}: {
  clause: FeatureRuleClause;
  attribute: ReactNode;
  values: ReactNode;
}) => (
  <Trans
    i18nKey={`form:${clauseSentenceKey(clause.operator, clause.values.length)}`}
    components={{
      attr: <strong className="text-gray-700">{attribute}</strong>,
      values: <Chips>{values}</Chips>
    }}
  />
);

const SegmentName = ({ id }: { id: string }) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { data } = useQueryUserSegment({
    params: { id, environmentId: currentEnvironment.id }
  });
  return <Chip>{data?.segment?.name || id}</Chip>;
};

const FlagSentence = ({ clause }: { clause: FeatureRuleClause }) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { data } = useQueryFeature({
    params: { id: clause.attribute, environmentId: currentEnvironment.id }
  });
  const variations = data?.feature?.variations ?? [];
  return (
    <Sentence
      clause={clause}
      attribute={data?.feature?.name || clause.attribute}
      values={clause.values.map(id => (
        <Chip key={id}>
          <VariationName variations={variations} id={id} />
        </Chip>
      ))}
    />
  );
};

const formatClauseDate = (value: string) => {
  const ms = Number(value) * 1000;
  return ms ? format(new Date(ms), 'yyyy/MM/dd HH:mm') : value;
};

const ClauseSentence = ({ clause }: { clause: FeatureRuleClause }) => {
  switch (clause.operator) {
    case FeatureRuleClauseOperator.FEATURE_FLAG:
      return <FlagSentence clause={clause} />;
    case FeatureRuleClauseOperator.SEGMENT:
      return (
        <Sentence
          clause={clause}
          attribute={clause.attribute}
          values={clause.values.map(id => (
            <SegmentName key={id} id={id} />
          ))}
        />
      );
    case FeatureRuleClauseOperator.BEFORE:
    case FeatureRuleClauseOperator.AFTER:
      return (
        <Sentence
          clause={clause}
          attribute={clause.attribute}
          values={clause.values.map(value => (
            <Chip key={value}>{formatClauseDate(value)}</Chip>
          ))}
        />
      );
    default:
      return (
        <Sentence
          clause={clause}
          attribute={clause.attribute}
          values={clause.values.map(value => (
            <Chip key={value}>{value}</Chip>
          ))}
        />
      );
  }
};

const RuleConditions = ({ rule }: { rule: FeatureRule }) => (
  <span className="flex flex-col gap-y-1 typo-para-small text-gray-600">
    {rule.clauses.map((clause, index) => (
      <span key={clause.id || index}>
        <Trans
          i18nKey={
            index === 0
              ? 'form:experiments.clause.first'
              : 'form:experiments.clause.next'
          }
          components={{ clause: <ClauseSentence clause={clause} /> }}
        />
      </span>
    ))}
  </span>
);

export default RuleConditions;
