// Copyright 2026 The Bucketeer Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package notifier

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	domainproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	senderproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription/sender"
)

func featureSnapshot(t *testing.T, feature *featureproto.Feature) string {
	t.Helper()
	data, err := json.Marshal(feature)
	require.NoError(t, err)
	return string(data)
}

func TestFeatureChangeSummary(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{locale.En, locale.Ja} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			notification := &senderproto.DomainEventNotification{
				EntityId: "flag",
				PreviousEntityData: `{"id":"flag","enabled":false,"tags":["team-a"],
                    "variations":[{"id":"v1","value":"true","name":"On"}],
                    "targets":[{"variation":"v1","users":["old","unchanged"]}]}`,
				EntityData: `{"id":"flag","enabled":true,"tags":["team-a","payments"],
                    "variations":[{"id":"v1","value":"true","name":"On"}],
                    "targets":[{"variation":"v1","users":["9941","unchanged"]}]}`,
			}
			actual := featureChangeSummary(notification, newTestLocalizer(lang))
			assert.Contains(t, actual, "false → true")
			assert.Contains(t, actual, `["team-a"] → ["payments","team-a"]`)
			assert.Contains(t, actual, `"On (true)"`)
			assert.NotContains(t, actual, "9941")
			assert.NotContains(t, actual, "old")
			assert.NotContains(t, actual, "unchanged")
			assert.Len(t, strings.Split(actual, "\n"), 4)
			if lang == locale.Ja {
				assert.Contains(t, actual, "有効")
				assert.Contains(t, actual, "追加したユーザー: 1 人")
				assert.Contains(t, actual, "削除したユーザー: 1 人")
			} else {
				assert.Contains(t, actual, "Enabled")
				assert.Contains(t, actual, "users added: 1")
				assert.Contains(t, actual, "users removed: 1")
			}
		})
	}
}

func TestFeatureChangeFallback(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"", "null", "{}", "[]", "invalid", `{"id":"other"}`} {
		t.Run(data, func(t *testing.T) {
			t.Parallel()
			for _, previous := range []bool{true, false} {
				n := &senderproto.DomainEventNotification{
					EntityId: "flag", EntityType: domainproto.Event_FEATURE,
					Type: domainproto.Event_FEATURE_UPDATED, Editor: &domainproto.Editor{},
					EntityData: `{"id":"flag"}`, PreviousEntityData: `{"id":"flag"}`,
				}
				if previous {
					n.PreviousEntityData = data
				} else {
					n.EntityData = data
				}
				assert.Empty(t, featureChangeSummary(n, newTestLocalizer(locale.En)))
				attachment, err := (&slackNotifier{webURL: "https://example.com"}).createDomainEventAttachment(
					n, newTestLocalizer(locale.En))
				require.NoError(t, err)
				assert.Contains(t, attachment.Text, "Feature flag has been updated")
				assert.Contains(t, attachment.Text, "Entity ID: flag")
			}
		})
	}
}

func TestFeatureChangeConfiguration(t *testing.T) {
	t.Parallel()
	n := &senderproto.DomainEventNotification{
		EntityId: "flag",
		PreviousEntityData: `{"id":"flag","version":1,"updated_at":1,
            "variations":[{"id":"v1","value":"old"}],
            "rules":[{"id":"rule1"}], "default_strategy":{"type":0,"fixed_strategy":{"variation":"v1"}}}`,
		EntityData: `{"id":"flag","version":2,"updated_at":2,
            "variations":[{"id":"v1","value":"new"},{"id":"v2","value":"other"}],
            "rules":[], "default_strategy":{"type":1,"rollout_strategy":{"variations":[{"variation":"v1","weight":100000}]}}}`,
	}
	summary := featureChangeSummary(n, newTestLocalizer(locale.En))
	assert.Contains(t, summary, "Default strategy / Strategy type:")
	assert.Contains(t, summary, "Rule:")
	assert.Contains(t, summary, "Variation (new) / Value:")
	assert.Contains(t, summary, `"old"`)
	assert.Contains(t, summary, `"new"`)
	assert.Contains(t, summary, `Variation: added "other"`)
	assert.NotContains(t, summary, "updated_at")
	assert.NotContains(t, summary, "version")
	n.EntityData, n.PreviousEntityData = n.PreviousEntityData, n.EntityData
	assert.Contains(t, featureChangeSummary(n, newTestLocalizer(locale.En)), `Variation: removed "other"`)
	assert.NotContains(t, featureChangeSummary(n, newTestLocalizer(locale.En)), "Variation (other) / Value:")
}

func TestFeatureChangeIgnoresBookkeepingAndTargetOrder(t *testing.T) {
	t.Parallel()
	n := &senderproto.DomainEventNotification{
		EntityId: "flag",
		PreviousEntityData: `{"id":"flag","version":1,"updated_at":1,
            "variations":[{"id":"v1","value":"true"},{"id":"v2","value":"false"}],
            "targets":[{"variation":"v1","users":["a","b"]}]}`,
		EntityData: `{"id":"flag","version":2,"updated_at":2,
            "variations":[{"id":"v2","value":"false"},{"id":"v1","value":"true"}],
            "targets":[{"variation":"v1","users":["b","a","a"]}]}`,
	}
	assert.Empty(t, featureChangeSummary(n, newTestLocalizer(locale.En)))
}

func TestFeatureChangeLimitsAndEscaping(t *testing.T) {
	t.Parallel()
	before := &featureproto.Feature{Id: "flag"}
	after := &featureproto.Feature{Id: "flag", Description: "<!channel>&" + strings.Repeat("界", 1000)}
	for i := 0; i < 15; i++ {
		after.Variations = append(after.Variations, &featureproto.Variation{
			Id: string(rune('a' + i)), Value: strings.Repeat("界", 1000),
		})
	}
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, after),
	}
	for _, lang := range []string{locale.En, locale.Ja} {
		summary := featureChangeSummary(n, newTestLocalizer(lang))
		assert.True(t, utf8.ValidString(summary))
		assert.Len(t, strings.Split(summary, "\n"), maxFeatureChanges+1)
		assert.Less(t, len(summary), 8000)
		assert.Contains(t, summary, "&lt;!channel&gt;&amp;")
		assert.NotContains(t, summary, "<!channel>")
		assert.Contains(t, summary, "…")
		assert.Contains(t, summary, newTestLocalizer(lang).MustLocalize(locale.NotificationFeatureChangesOmitted))
	}
}

func TestFeatureChangeAttachment(t *testing.T) {
	t.Parallel()
	for _, entity := range []domainproto.Event_EntityType{domainproto.Event_FEATURE, domainproto.Event_SEGMENT} {
		n := &senderproto.DomainEventNotification{
			EntityId: "flag", EntityType: entity, Type: domainproto.Event_FEATURE_UPDATED,
			Editor: &domainproto.Editor{Email: "editor@example.com"}, EnvironmentName: "Production", EnvironmentUrlCode: "prod",
			PreviousEntityData: `{"id":"flag","enabled":false}`, EntityData: `{"id":"flag","enabled":true}`,
		}
		attachment, err := (&slackNotifier{webURL: "https://example.com"}).createDomainEventAttachment(n, newTestLocalizer(locale.En))
		require.NoError(t, err)
		assert.Equal(t, "editor@example.com", attachment.AuthorName)
		assert.Contains(t, attachment.Text, "Environment: Production")
		assert.Contains(t, attachment.Text, "Entity ID: flag")
		if entity == domainproto.Event_FEATURE {
			assert.Contains(t, attachment.Text, "Enabled: false → true")
			assert.Contains(t, attachment.Text, "https://example.com/prod/features/flag")
		} else {
			assert.NotContains(t, attachment.Text, "Enabled:")
		}
	}
}

func TestFeatureChangeWithVariationSchema(t *testing.T) {
	t.Parallel()
	before := &featureproto.Feature{
		Id: "flag",
		VariationValueSchema: &featureproto.VariationValueSchema{
			Type: featureproto.VariationValueSchema_REGEX,
			Validator: &featureproto.VariationValueSchema_RegexValidator_{
				RegexValidator: &featureproto.VariationValueSchema_RegexValidator{Pattern: "^old$"},
			},
		},
	}
	// Use the actual domain-event JSON encoding, including the oneof wrapper.
	after := &featureproto.Feature{Id: "flag", Enabled: true, VariationValueSchema: before.VariationValueSchema}
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, after),
	}
	summary := featureChangeSummary(n, newTestLocalizer(locale.En))
	assert.Equal(t, "• Enabled: false → true", summary)
	after.VariationValueSchema = &featureproto.VariationValueSchema{Type: featureproto.VariationValueSchema_ENUM}
	n.EntityData = featureSnapshot(t, after)
	assert.Contains(t, featureChangeSummary(n, newTestLocalizer(locale.En)), "Variation value schema:")
}

func TestFeatureChangeRuleClauseValuesWithRealisticIDs(t *testing.T) {
	t.Parallel()
	const (
		ruleID      = "d48293e5-b591-4e62-a72d-3f61ce371277"
		clauseID    = "959bcbed-9cfb-48b0-9134-44f743ad2172"
		variationID = "3749d3ec-6273-428c-8c41-1d5ea0998911"
	)
	before := &featureproto.Feature{
		Id: "flag",
		Rules: []*featureproto.Rule{{
			Id: ruleID,
			Strategy: &featureproto.Strategy{
				Type:          featureproto.Strategy_FIXED,
				FixedStrategy: &featureproto.FixedStrategy{Variation: variationID},
			},
			Clauses: []*featureproto.Clause{{
				Id: clauseID, Attribute: "country", Operator: featureproto.Clause_EQUALS, Values: []string{"US"},
			}},
		}},
	}
	var after featureproto.Feature
	require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
	after.Rules[0].Clauses[0].Values = []string{"JP"}
	// The original whole-rule rendering loses the changed values behind UUIDs.
	assert.Equal(t, featureChangeValue(before.Rules), featureChangeValue(after.Rules))
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
	}
	for _, lang := range []string{locale.En, locale.Ja} {
		summary := featureChangeSummary(n, newTestLocalizer(lang))
		assert.Contains(t, summary, ruleID)
		assert.Contains(t, summary, clauseID)
		assert.Contains(t, summary, "country: "+newTestLocalizer(lang).MustLocalizeWithTemplate(
			locale.NotificationFeatureClauseValueCountsTemplate, "1", "1"))
		assert.NotContains(t, summary, "US")
		assert.NotContains(t, summary, "JP")
		assert.NotContains(t, summary, variationID)
		assert.Len(t, strings.Split(summary, "\n"), 1)
	}
}

func TestFeatureChangeRulesAndClauses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, before, after string
		contains            []string
		empty               bool
	}{
		{
			name:   "changed clause fields",
			before: `[{"id":"rule","clauses":[{"id":"clause","attribute":"country","operator":0,"values":["US"]}]}]`,
			after:  `[{"id":"rule","clauses":[{"id":"clause","attribute":"region","operator":1,"values":["JP"]}]}]`,
			contains: []string{`Rule attribute: "country" → "region"`, `Rule operator: "EQUALS" → "IN"`,
				`region: values added: 1, removed: 1`},
		},
		{
			name:     "rule added",
			before:   `[]`,
			after:    `[{"id":"rule","clauses":[{"id":"clause","attribute":"country","values":["JP"]}]}]`,
			contains: []string{`Rule: added "rule"`},
		},
		{
			name:     "clause removed",
			before:   `[{"id":"rule","clauses":[{"id":"clause","attribute":"country","values":["US"]}]}]`,
			after:    `[{"id":"rule"}]`,
			contains: []string{`Rule condition: removed "clause"`},
		},
		{
			name:     "rule order changed",
			before:   `[{"id":"first"},{"id":"second"}]`,
			after:    `[{"id":"second"},{"id":"first"}]`,
			contains: []string{`Rules order (first): 1 → 2`, `Rules order (second): 2 → 1`},
		},
		{
			name:   "clause and condition value order ignored",
			before: `[{"id":"rule","clauses":[{"id":"a","values":["US","JP"]},{"id":"b"}]}]`,
			after:  `[{"id":"rule","clauses":[{"id":"b"},{"id":"a","values":["JP","US"]}]}]`,
			empty:  true,
		},
		{
			name:     "shared condition values omitted",
			before:   `[{"id":"rule","clauses":[{"id":"clause","attribute":"country","values":["shared","US"]}]}]`,
			after:    `[{"id":"rule","clauses":[{"id":"clause","attribute":"country","values":["shared","JP"]}]}]`,
			contains: []string{`country: values added: 1, removed: 1`},
		},
		{
			name:   "null entries ignored",
			before: `[null,{"id":"rule","clauses":[null]}]`,
			after:  `[{"id":"rule"}]`,
			empty:  true,
		},
		{
			name:     "rule and attribute escaped",
			before:   `[{"id":"<!channel>","clauses":[{"id":"<clause>","attribute":"<country>","values":["US"]}]}]`,
			after:    `[{"id":"<!channel>","clauses":[{"id":"<clause>","attribute":"<country>","values":["JP"]}]}]`,
			contains: []string{`Rule (&lt;!channel&gt;)`, `Rule condition (&lt;clause&gt;)`, `&lt;country&gt;: values added: 1, removed: 1`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: `{"id":"flag","rules":` + tt.before + `}`,
				EntityData: `{"id":"flag","rules":` + tt.after + `}`,
			}
			summary := featureChangeSummary(n, newTestLocalizer(locale.En))
			if tt.empty {
				assert.Empty(t, summary)
			}
			for _, expected := range tt.contains {
				assert.Contains(t, summary, expected)
			}
			assert.NotContains(t, summary, "shared")
		})
	}
}

func TestFeatureChangeRolloutAudienceWithRealisticIDs(t *testing.T) {
	t.Parallel()
	const (
		firstID  = "3749d3ec-6273-428c-8c41-1d5ea0998911"
		secondID = "d48293e5-b591-4e62-a72d-3f61ce371277"
	)
	beforeStrategy := &featureproto.Strategy{
		Type: featureproto.Strategy_ROLLOUT,
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: firstID, Weight: 50000}, {Variation: secondID, Weight: 50000},
			},
			Audience: &featureproto.Audience{Percentage: 10, DefaultVariation: firstID},
		},
	}
	var afterStrategy featureproto.Strategy
	data, err := json.Marshal(beforeStrategy)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &afterStrategy))
	afterStrategy.RolloutStrategy.Audience.Percentage = 20
	// Demonstrate that the original truncated strategy snippets hide the change.
	assert.Equal(t, featureChangeValue(beforeStrategy), featureChangeValue(&afterStrategy))
	for _, scope := range []string{"default", "rule"} {
		t.Run(scope, func(t *testing.T) {
			t.Parallel()
			before, after := &featureproto.Feature{Id: "flag"}, &featureproto.Feature{Id: "flag"}
			if scope == "default" {
				before.DefaultStrategy, after.DefaultStrategy = beforeStrategy, &afterStrategy
			} else {
				before.Rules = []*featureproto.Rule{{Id: "rule", Strategy: beforeStrategy}}
				after.Rules = []*featureproto.Rule{{Id: "rule", Strategy: &afterStrategy}}
			}
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, after),
			}
			for _, lang := range []string{locale.En, locale.Ja} {
				l := newTestLocalizer(lang)
				summary := featureChangeSummary(n, l)
				assert.Contains(t, summary, l.MustLocalize(locale.NotificationFeatureAudiencePercentage)+": 10 → 20")
				assert.NotContains(t, summary, firstID)
				assert.NotContains(t, summary, secondID)
				assert.Len(t, strings.Split(summary, "\n"), 1)
			}
		})
	}
}

func TestFeatureChangeStrategyLeaves(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, before, after string
		want                []string
		empty               bool
	}{
		{
			name:   "weights",
			before: `{"type":1,"rollout_strategy":{"variations":[{"variation":"a","weight":10000},{"variation":"b","weight":90000}]}}`,
			after:  `{"type":1,"rollout_strategy":{"variations":[{"variation":"a","weight":20000},{"variation":"b","weight":80000}]}}`,
			want:   []string{"Rollout weight (a): 10000 → 20000", "Rollout weight (b): 90000 → 80000"},
		},
		{
			name:   "audience default",
			before: `{"type":1,"rollout_strategy":{"audience":{"percentage":10,"default_variation":"a"}}}`,
			after:  `{"type":1,"rollout_strategy":{"audience":{"percentage":10,"default_variation":"b"}}}`,
			want:   []string{`Audience default variation: "a" → "b"`},
		},
		{
			name:   "audience added at zero percent",
			before: `{"type":1,"rollout_strategy":{}}`,
			after:  `{"type":1,"rollout_strategy":{"audience":{"percentage":0}}}`,
			want:   []string{"Audience percentage: added 0"},
		},
		{
			name:   "audience removed",
			before: `{"type":1,"rollout_strategy":{"audience":{"percentage":10,"default_variation":"a"}}}`,
			after:  `{"type":1,"rollout_strategy":{}}`,
			want:   []string{"Audience percentage: removed 10", `Audience default variation: removed "a"`},
		},
		{
			name:   "fixed variation",
			before: `{"type":0,"fixed_strategy":{"variation":"a"}}`,
			after:  `{"type":0,"fixed_strategy":{"variation":"b"}}`,
			want:   []string{`Variation: "a" → "b"`},
		},
		{
			name:   "strategy added",
			before: `null`, after: `{"type":0,"fixed_strategy":{"variation":"a"}}`,
			want: []string{`Strategy type: added "FIXED"`, `Variation: added "a"`},
		},
		{
			name:   "strategy removed",
			before: `{"type":1,"rollout_strategy":{"variations":[{"variation":"a","weight":100000}]}}`, after: `null`,
			want: []string{`Strategy type: removed "ROLLOUT"`, `Rollout weight (a): removed 100000`},
		},
		{
			name:   "rollout variation order changes cohort assignment",
			before: `{"type":1,"rollout_strategy":{"variations":[{"variation":"a","weight":10000},{"variation":"b","weight":90000}]}}`,
			after:  `{"type":1,"rollout_strategy":{"variations":[{"variation":"b","weight":90000},{"variation":"a","weight":10000}]}}`,
			want:   []string{"Rollout order (a): 1 → 2", "Rollout order (b): 2 → 1"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := &senderproto.DomainEventNotification{
				EntityId:           "flag",
				PreviousEntityData: `{"id":"flag","default_strategy":` + tt.before + `}`,
				EntityData:         `{"id":"flag","default_strategy":` + tt.after + `}`,
			}
			summary := featureChangeSummary(n, newTestLocalizer(locale.En))
			for _, want := range tt.want {
				assert.Contains(t, summary, want)
			}
			if tt.empty {
				assert.Empty(t, summary)
			}
		})
	}
}

func TestFeatureChangeRulePriorityWithAdditionsAndRemovals(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name          string
		before, after []string
		reordered     bool
	}{
		{"delete and reorder", []string{"A", "B", "C"}, []string{"B", "A"}, true},
		{"add and reorder", []string{"A", "B"}, []string{"B", "A", "C"}, true},
		{"replace and reorder", []string{"A", "B", "C"}, []string{"B", "A", "D"}, true},
		{"delete only", []string{"A", "C", "B"}, []string{"A", "B"}, false},
		{"insert only", []string{"A", "B"}, []string{"C", "A", "B"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			before, after := &featureproto.Feature{Id: "flag"}, &featureproto.Feature{Id: "flag"}
			for _, id := range tt.before {
				before.Rules = append(before.Rules, &featureproto.Rule{Id: id})
			}
			for _, id := range tt.after {
				after.Rules = append(after.Rules, &featureproto.Rule{Id: id})
			}
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, after),
			}
			summary := featureChangeSummary(n, newTestLocalizer(locale.En))
			if tt.reordered {
				assert.Contains(t, summary, "Rules order (A): 1 → 2")
				assert.Contains(t, summary, "Rules order (B): 2 → 1")
			} else {
				assert.NotContains(t, summary, "Rules order")
			}
		})
	}
}

func TestFeatureChangeVariationMetadataWithLongValue(t *testing.T) {
	t.Parallel()
	const variationID = "3749d3ec-6273-428c-8c41-1d5ea0998911"
	value := `{"content":"` + strings.Repeat("界", 200) + `"}`
	for _, field := range []string{"name", "description"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			before := &featureproto.Feature{
				Id: "flag", OffVariation: variationID,
				Variations: []*featureproto.Variation{{
					Id: variationID, Value: value, Name: "old name", Description: "old description",
				}},
			}
			var after featureproto.Feature
			require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
			labelID, oldValue, newValue := locale.NotificationFeatureName, "old name", "new name"
			if field == "name" {
				after.Variations[0].Name = newValue
			} else {
				labelID, oldValue, newValue = locale.NotificationFeatureDescription, "old description", "new description"
				after.Variations[0].Description = newValue
			}
			// The original whole-variation rendering hides these metadata changes.
			assert.Equal(t, featureChangeValue(before.Variations[0]), featureChangeValue(after.Variations[0]))
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
			}
			for _, lang := range []string{locale.En, locale.Ja} {
				l := newTestLocalizer(lang)
				summary := featureChangeSummary(n, l)
				assert.NotContains(t, summary, variationID)
				assert.Contains(t, summary, after.Variations[0].Name)
				assert.Contains(t, summary, l.MustLocalize(labelID)+`: "`+oldValue+`" → "`+newValue+`"`)
				assert.NotContains(t, summary, l.MustLocalize(locale.OffVariation))
				assert.NotContains(t, summary, value)
				assert.Len(t, strings.Split(summary, "\n"), 1)
			}
		})
	}
}

func TestFeatureChangeOffVariationIdentity(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, before, after string
		want                string
		unchanged           bool
	}{
		{
			name:   "rename referenced variation",
			before: `{"id":"flag","off_variation":"a","variations":[{"id":"a","name":"old","value":"false"}]}`,
			after:  `{"id":"flag","off_variation":"a","variations":[{"id":"a","name":"new","value":"false"}]}`,
			want:   `Name: "old" → "new"`, unchanged: true,
		},
		{
			name:   "change referenced value",
			before: `{"id":"flag","off_variation":"a","variations":[{"id":"a","value":"old"}]}`,
			after:  `{"id":"flag","off_variation":"a","variations":[{"id":"a","value":"new"}]}`,
			want:   `Value: "old" → "new"`, unchanged: true,
		},
		{
			name:   "switch IDs with identical labels",
			before: `{"id":"flag","off_variation":"a","variations":[{"id":"a","value":"false"},{"id":"b","value":"false"}]}`,
			after:  `{"id":"flag","off_variation":"b","variations":[{"id":"a","value":"false"},{"id":"b","value":"false"}]}`,
			want:   `Off variation: "a (false)" → "b (false)"`,
		},
		{
			name:   "switch IDs with readable names",
			before: `{"id":"flag","off_variation":"a","variations":[{"id":"a","name":"Off","value":"false"},{"id":"b","name":"On","value":"true"}]}`,
			after:  `{"id":"flag","off_variation":"b","variations":[{"id":"a","name":"Off","value":"false"},{"id":"b","name":"On","value":"true"}]}`,
			want:   `Off variation: "a (Off (false))" → "b (On (true))"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: tt.before, EntityData: tt.after,
			}
			summary := featureChangeSummary(n, newTestLocalizer(locale.En))
			assert.Contains(t, summary, tt.want)
			assert.Len(t, strings.Split(summary, "\n"), 1)
			if tt.unchanged {
				assert.NotContains(t, summary, "Off variation")
			}
		})
	}
}

func TestFeatureChangeTagsAsSet(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, before, after, want string
	}{
		{"reorder", `["a","b"]`, `["b","a"]`, ""},
		{"duplicates", `["a","a","b"]`, `["b","a"]`, ""},
		{"empty representations", `null`, `[]`, ""},
		{"membership change", `["b","a","a"]`, `["c","b"]`, `Tag: ["a","b"] → ["b","c"]`},
		{"add", `[]`, `["b","a"]`, `Tag: [] → ["a","b"]`},
		{"remove", `["b","a"]`, `[]`, `Tag: ["a","b"] → []`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: `{"id":"flag","tags":` + tt.before + `}`,
				EntityData: `{"id":"flag","tags":` + tt.after + `}`,
			}
			summary := featureChangeSummary(n, newTestLocalizer(locale.En))
			if tt.want == "" {
				assert.Empty(t, summary)
			} else {
				assert.Equal(t, "• "+tt.want, summary)
			}
		})
	}
}

func TestFeatureChangeStrategyPresentationOrder(t *testing.T) {
	t.Parallel()
	const (
		firstID  = "3749d3ec-6273-428c-8c41-1d5ea0998911"
		secondID = "d48293e5-b591-4e62-a72d-3f61ce371277"
	)
	for _, scope := range []string{"default", "rule"} {
		t.Run(scope, func(t *testing.T) {
			t.Parallel()
			variations := []*featureproto.Variation{
				{Id: firstID, Name: "Off", Value: "false"},
				{Id: secondID, Name: "On", Value: "true"},
			}
			before := &featureproto.Feature{Id: "flag", Variations: variations}
			after := &featureproto.Feature{Id: "flag", Variations: variations}
			oldStrategy := &featureproto.Strategy{
				Type:          featureproto.Strategy_FIXED,
				FixedStrategy: &featureproto.FixedStrategy{Variation: firstID},
			}
			newStrategy := &featureproto.Strategy{
				Type: featureproto.Strategy_ROLLOUT,
				RolloutStrategy: &featureproto.RolloutStrategy{
					Audience: &featureproto.Audience{Percentage: 20, DefaultVariation: secondID},
					Variations: []*featureproto.RolloutStrategy_Variation{
						{Variation: firstID, Weight: 50000}, {Variation: secondID, Weight: 50000},
					},
				},
			}
			if scope == "default" {
				before.DefaultStrategy, after.DefaultStrategy = oldStrategy, newStrategy
			} else {
				before.Rules = []*featureproto.Rule{{Id: "rule", Strategy: oldStrategy}}
				after.Rules = []*featureproto.Rule{{Id: "rule", Strategy: newStrategy}}
			}
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, after),
			}
			for _, lang := range []string{locale.En, locale.Ja} {
				l := newTestLocalizer(lang)
				summary := featureChangeSummary(n, l)
				lastPosition := -1
				for _, key := range []string{
					locale.NotificationFeatureAudiencePercentage,
					locale.NotificationFeatureAudienceDefaultVariation,
					locale.NotificationFeatureStrategyType,
					locale.Variation,
					locale.NotificationFeatureRolloutWeight,
				} {
					position := strings.Index(summary, " / "+l.MustLocalize(key))
					require.NotEqual(t, -1, position, summary)
					assert.Greater(t, position, lastPosition, summary)
					lastPosition = position
				}
				assert.Contains(t, summary, `"On (true)"`)
				assert.Contains(t, summary, `"Off (false)"`)
				assert.Contains(t, summary, "(Off (false)): "+l.MustLocalizeWithTemplate(
					locale.NotificationFeatureValueAddedTemplate, "50000"))
				assert.NotContains(t, summary, firstID)
				assert.NotContains(t, summary, secondID)
			}
		})
	}
}

func TestFeatureChangeVariationLabels(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, before, after string
		want, absent        []string
	}{
		{
			name:   "fixed reference uses both snapshots",
			before: `{"id":"flag","variations":[{"id":"a","name":"Old","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"a"}}}`,
			after:  `{"id":"flag","variations":[{"id":"b","name":"New","value":"true"}],"default_strategy":{"fixed_strategy":{"variation":"b"}}}`,
			want: []string{`Default strategy / Variation: "Old (false)" → "New (true)"`,
				`Variation: removed "Old (false)"`, `Variation: added "New (true)"`},
		},
		{
			name:   "fixed reference falls back to missing ID",
			before: `{"id":"flag","variations":[{"id":"a","name":"Off","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"a"}}}`,
			after:  `{"id":"flag","variations":[{"id":"a","name":"Off","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"missing"}}}`,
			want:   []string{`Variation: "Off (false)" → "missing"`},
		},
		{
			name:   "unchanged fixed reference ignores rename",
			before: `{"id":"flag","variations":[{"id":"a","name":"Old","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"a"}}}`,
			after:  `{"id":"flag","variations":[{"id":"a","name":"New","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"a"}}}`,
			want:   []string{`Variation (New (false)) / Name: "Old" → "New"`},
			absent: []string{"Default strategy"},
		},
		{
			name:   "unchanged audience reference ignores rename",
			before: `{"id":"flag","variations":[{"id":"a","name":"Old","value":"false"}],"default_strategy":{"type":1,"rollout_strategy":{"audience":{"percentage":10,"default_variation":"a"}}}}`,
			after:  `{"id":"flag","variations":[{"id":"a","name":"New","value":"false"}],"default_strategy":{"type":1,"rollout_strategy":{"audience":{"percentage":10,"default_variation":"a"}}}}`,
			want:   []string{`Variation (New (false)) / Name: "Old" → "New"`},
			absent: []string{"Audience default variation"},
		},
		{
			name:   "different IDs with identical labels still show a switch",
			before: `{"id":"flag","variations":[{"id":"a","value":"false"},{"id":"b","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"a"}}}`,
			after:  `{"id":"flag","variations":[{"id":"a","value":"false"},{"id":"b","value":"false"}],"default_strategy":{"fixed_strategy":{"variation":"b"}}}`,
			want:   []string{`Variation: "a (false)" → "b (false)"`},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := &senderproto.DomainEventNotification{
				EntityId: "flag", PreviousEntityData: tt.before, EntityData: tt.after,
			}
			summary := featureChangeSummary(n, newTestLocalizer(locale.En))
			for _, want := range tt.want {
				assert.Contains(t, summary, want)
			}
			for _, absent := range tt.absent {
				assert.NotContains(t, summary, absent)
			}
		})
	}
}

func TestFeatureChangeRolloutLabels(t *testing.T) {
	t.Parallel()
	before := &featureproto.Feature{
		Id: "flag",
		Variations: []*featureproto.Variation{
			{Id: "a", Name: "Off", Value: "false"},
			{Id: "b", Name: "On", Value: "true"},
		},
		DefaultStrategy: &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{
				Audience: &featureproto.Audience{Percentage: 10, DefaultVariation: "a"},
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: "a", Weight: 10000}, {Variation: "b", Weight: 90000},
				},
			},
		},
	}
	var after featureproto.Feature
	require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
	after.DefaultStrategy.RolloutStrategy.Audience.DefaultVariation = "b"
	after.DefaultStrategy.RolloutStrategy.Variations = []*featureproto.RolloutStrategy_Variation{
		{Variation: "b", Weight: 80000}, {Variation: "a", Weight: 20000},
	}
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
	}
	summary := featureChangeSummary(n, newTestLocalizer(locale.En))
	assert.Contains(t, summary, `Audience default variation: "Off (false)" → "On (true)"`)
	assert.Contains(t, summary, "Rollout weight (Off (false)): 10000 → 20000")
	assert.Contains(t, summary, "Rollout weight (On (true)): 90000 → 80000")
	assert.Contains(t, summary, "Rollout order (Off (false)): 1 → 2")
	assert.Contains(t, summary, "Rollout order (On (true)): 2 → 1")
	assert.NotContains(t, summary, "Rollout weight (a)")
	assert.NotContains(t, summary, "Rollout order (b)")
}

func TestFeatureChangeStrategyReferenceWithLongLabels(t *testing.T) {
	t.Parallel()
	const firstID = "3749d3ec-6273-428c-8c41-1d5ea0998911"
	const secondID = "d48293e5-b591-4e62-a72d-3f61ce371277"
	value := strings.Repeat("x", 300)
	before := &featureproto.Feature{
		Id: "flag",
		Variations: []*featureproto.Variation{
			{Id: firstID, Name: "Long", Value: value + "old"},
			{Id: secondID, Name: "Long", Value: value + "new"},
		},
		DefaultStrategy: &featureproto.Strategy{
			FixedStrategy: &featureproto.FixedStrategy{Variation: firstID},
		},
	}
	var after featureproto.Feature
	require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
	after.DefaultStrategy.FixedStrategy.Variation = secondID
	assert.Equal(t, featureChangeValue(variationLabel(before, firstID)),
		featureChangeValue(variationLabel(&after, secondID)))
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
	}
	summary := featureChangeSummary(n, newTestLocalizer(locale.En))
	assert.Contains(t, summary, firstID)
	assert.Contains(t, summary, secondID)
	assert.Contains(t, summary, " → ")
	assert.Len(t, strings.Split(summary, "\n"), 1)
}

func TestFeatureChangeEscapesVariationContext(t *testing.T) {
	t.Parallel()
	before := &featureproto.Feature{
		Id:         "flag",
		Variations: []*featureproto.Variation{{Id: "a", Name: "Off\n<!channel>&", Value: "false"}},
		DefaultStrategy: &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{{Variation: "a", Weight: 10000}},
			},
		},
	}
	var after featureproto.Feature
	require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
	after.DefaultStrategy.RolloutStrategy.Variations[0].Weight = 20000
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
	}
	summary := featureChangeSummary(n, newTestLocalizer(locale.En))
	assert.Contains(t, summary, `Off\n&lt;!channel&gt;&amp; (false)`)
	assert.NotContains(t, summary, "<!channel>")
	assert.Len(t, strings.Split(summary, "\n"), 1)
}

func TestFeatureChangeTargetingCountsDoNotExposeValues(t *testing.T) {
	t.Parallel()
	before := &featureproto.Feature{
		Id:         "flag",
		Variations: []*featureproto.Variation{{Id: "a", Name: "On", Value: "true"}},
		Targets: []*featureproto.Target{{Variation: "a", Users: []string{
			"kept-target@example.test", "old-target@example.test", "old-target@example.test",
		}}},
		Rules: []*featureproto.Rule{{Id: "rule", Clauses: []*featureproto.Clause{{
			Id: "clause", Attribute: "email", Operator: featureproto.Clause_IN,
			Values: []string{"kept-clause@example.test", "old-clause@example.test", "old-clause@example.test"},
		}}}},
	}
	var after featureproto.Feature
	require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
	after.Targets[0].Users = []string{"kept-target@example.test", "new-target@example.test"}
	after.Rules[0].Clauses[0].Values = []string{"kept-clause@example.test", "new-clause@example.test"}
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", EntityType: domainproto.Event_FEATURE, Type: domainproto.Event_FEATURE_UPDATED,
		Editor:             &domainproto.Editor{Email: "editor@example.test"},
		PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
	}
	for _, lang := range []string{locale.En, locale.Ja} {
		l := newTestLocalizer(lang)
		attachment, err := (&slackNotifier{webURL: "https://example.com"}).createDomainEventAttachment(n, l)
		require.NoError(t, err)
		for _, template := range []string{locale.NotificationFeatureTargetAdded, locale.NotificationFeatureTargetRemoved} {
			assert.Contains(t, attachment.Text, l.MustLocalizeWithTemplate(template, `"On (true)"`, "1"))
		}
		// Equal cardinalities still report one replacement, rather than disappearing as 2 -> 2.
		assert.Contains(t, attachment.Text, l.MustLocalizeWithTemplate(
			locale.NotificationFeatureClauseValueCountsTemplate, "1", "1"))
		for _, confidential := range []string{
			"kept-target@example.test", "old-target@example.test", "new-target@example.test",
			"kept-clause@example.test", "old-clause@example.test", "new-clause@example.test",
		} {
			assert.NotContains(t, attachment.Text, confidential)
		}
	}
}

func TestFeatureChangeWholeItemsUseOneLineEach(t *testing.T) {
	t.Parallel()
	empty := &featureproto.Feature{Id: "flag"}
	populated := &featureproto.Feature{Id: "flag", Enabled: true}
	for _, id := range []string{"one", "two", "three", "four"} {
		populated.Variations = append(populated.Variations, &featureproto.Variation{
			Id: id, Name: "Name " + id, Value: id, Description: "hidden detailed description",
		})
		populated.Rules = append(populated.Rules, &featureproto.Rule{
			Id:       "rule-" + id,
			Strategy: &featureproto.Strategy{FixedStrategy: &featureproto.FixedStrategy{Variation: id}},
			Clauses: []*featureproto.Clause{
				{Id: "first", Attribute: "email", Values: []string{"first-secret@example.test"}},
				{Id: "second", Attribute: "email", Values: []string{"second-secret@example.test"}},
			},
		})
	}
	for _, removed := range []bool{false, true} {
		before, after := empty, populated
		template := locale.NotificationFeatureValueAddedTemplate
		if removed {
			before, after = populated, empty
			template = locale.NotificationFeatureValueRemovedTemplate
		}
		n := &senderproto.DomainEventNotification{
			EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, after),
		}
		for _, lang := range []string{locale.En, locale.Ja} {
			l := newTestLocalizer(lang)
			summary := featureChangeSummary(n, l)
			// Four whole rules + four whole variations + enabled state all fit the ten-line budget.
			assert.Len(t, strings.Split(summary, "\n"), 9)
			assert.NotContains(t, summary, l.MustLocalize(locale.NotificationFeatureChangesOmitted))
			assert.Contains(t, summary, l.MustLocalize(locale.Rule)+": "+
				l.MustLocalizeWithTemplate(template, `"rule-one"`))
			assert.Contains(t, summary, l.MustLocalize(locale.Variation)+": "+
				l.MustLocalizeWithTemplate(template, `"Name one (one)"`))
			assert.NotContains(t, summary, "hidden detailed description")
			assert.NotContains(t, summary, "secret@example.test")
			assert.NotContains(t, summary, ": null")
			assert.NotContains(t, summary, `→ ""`)
		}
	}
}

func TestFeatureChangeMissingSettingsUseReadableWording(t *testing.T) {
	t.Parallel()
	before := &featureproto.Feature{
		Id: "flag", Description: "old description",
		DefaultStrategy: &featureproto.Strategy{
			Type:            featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{Audience: &featureproto.Audience{Percentage: 0}},
		},
	}
	var after featureproto.Feature
	require.NoError(t, json.Unmarshal([]byte(featureSnapshot(t, before)), &after))
	after.Name = "new name"
	after.Description = ""
	after.Enabled = true
	after.DefaultStrategy.RolloutStrategy.Audience.Percentage = 10
	n := &senderproto.DomainEventNotification{
		EntityId: "flag", PreviousEntityData: featureSnapshot(t, before), EntityData: featureSnapshot(t, &after),
	}
	for _, lang := range []string{locale.En, locale.Ja} {
		l := newTestLocalizer(lang)
		summary := featureChangeSummary(n, l)
		assert.Contains(t, summary, l.MustLocalize(locale.NotificationFeatureName)+": "+
			l.MustLocalizeWithTemplate(locale.NotificationFeatureValueAddedTemplate, `"new name"`))
		assert.Contains(t, summary, l.MustLocalize(locale.NotificationFeatureDescription)+": "+
			l.MustLocalizeWithTemplate(locale.NotificationFeatureValueRemovedTemplate, `"old description"`))
		assert.Contains(t, summary, l.MustLocalize(locale.NotificationFeatureEnabled)+": false → true")
		assert.Contains(t, summary, l.MustLocalize(locale.NotificationFeatureAudiencePercentage)+": 0 → 10")
		assert.NotContains(t, summary, ": null")
		assert.NotContains(t, summary, `: ""`)
		assert.NotContains(t, summary, `→ ""`)
	}
}
