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
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	senderproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription/sender"
)

const (
	maxFeatureChanges          = 10
	maxFeatureChangeValueRunes = 180
	maxFeatureChangeLabelRunes = 80
)

// Domain events use encoding/json for snapshots. Keep the schema as JSON
// because its protobuf oneof cannot be decoded by encoding/json into an interface.
type featureChangeSnapshot struct {
	featureproto.Feature
	VariationValueSchema interface{} `json:"variation_value_schema"`
}

// Snapshots are optional on older notifications. Invalid or mismatched snapshots
// must never prevent delivery of the original notification.
func featureChangeSummary(n *senderproto.DomainEventNotification, l locale.Localizer) string {
	var before, after featureChangeSnapshot
	if json.Unmarshal([]byte(n.PreviousEntityData), &before) != nil ||
		json.Unmarshal([]byte(n.EntityData), &after) != nil ||
		before.Id == "" || before.Id != after.Id || after.Id != n.EntityId {
		return ""
	}
	oldVariations, newVariations := variationMap(&before.Feature), variationMap(&after.Feature)
	resolveVariation := func(id string, previous bool) string {
		feature, fallback, variations := &after.Feature, &before.Feature, newVariations
		if previous {
			feature, fallback, variations = &before.Feature, &after.Feature, oldVariations
		}
		if variations[id] == nil {
			feature = fallback
		}
		return variationLabel(feature, id)
	}
	lines := make([]string, 0, maxFeatureChanges+1)
	emit := func(label, text string) {
		lines = append(lines, "• "+label+": "+text)
	}
	add := func(label string, oldValue, newValue interface{}) {
		if reflect.DeepEqual(oldValue, newValue) {
			return
		}
		oldMissing, newMissing := featureChangeValueMissing(oldValue), featureChangeValueMissing(newValue)
		switch {
		case oldMissing && newMissing:
			return
		case oldMissing:
			emit(label, l.MustLocalizeWithTemplate(locale.NotificationFeatureValueAddedTemplate,
				featureChangeValue(newValue)))
		case newMissing:
			emit(label, l.MustLocalizeWithTemplate(locale.NotificationFeatureValueRemovedTemplate,
				featureChangeValue(oldValue)))
		default:
			emit(label, featureChangeValue(oldValue)+" → "+featureChangeValue(newValue))
		}
	}
	fields := []struct {
		label         string
		before, after interface{}
	}{
		{locale.NotificationFeatureEnabled, before.Enabled, after.Enabled},
		{locale.NotificationFeatureArchived, before.Archived, after.Archived},
		{locale.NotificationFeatureDeleted, before.Deleted, after.Deleted},
		{locale.NotificationFeatureName, before.Name, after.Name},
		{locale.NotificationFeatureDescription, before.Description, after.Description},
		{locale.Tag,
			sortedKeys(featureValueSet(before.Tags), nil),
			sortedKeys(featureValueSet(after.Tags), nil)},
		{locale.Prerequisite, before.Prerequisites, after.Prerequisites},
		{locale.NotificationFeatureVariationType, before.VariationType.String(), after.VariationType.String()},
		{locale.NotificationFeatureVariationSchema, before.VariationValueSchema, after.VariationValueSchema},
	}
	for _, field := range fields {
		add(l.MustLocalize(field.label), field.before, field.after)
	}
	if before.OffVariation != after.OffVariation {
		add(l.MustLocalize(locale.OffVariation),
			variationReference(&before.Feature, before.OffVariation),
			variationReference(&after.Feature, after.OffVariation))
	}
	addFeatureStrategyChanges(l.MustLocalize(locale.DefaultStrategy),
		before.DefaultStrategy, after.DefaultStrategy, l, resolveVariation, add)
	addFeatureRuleChanges(before.Rules, after.Rules, l, resolveVariation, add, emit)
	// Match variations by stable ID so adding one does not report unrelated
	// variations as changed just because their array positions moved.
	for _, id := range sortedKeys(oldVariations, newVariations) {
		oldVariation, newVariation := oldVariations[id], newVariations[id]
		label := l.MustLocalize(locale.Variation) + " (" + featureChangeLabel(resolveVariation(id, false)) + ")"
		if oldVariation == nil || newVariation == nil {
			var oldLabel, newLabel interface{}
			if oldVariation != nil {
				oldLabel = resolveVariation(id, true)
				if oldLabel == "" {
					oldLabel = id
				}
			}
			if newVariation != nil {
				newLabel = resolveVariation(id, false)
				if newLabel == "" {
					newLabel = id
				}
			}
			add(l.MustLocalize(locale.Variation), oldLabel, newLabel)
			continue
		}
		add(label+" / "+l.MustLocalize(locale.NotificationFeatureName), oldVariation.GetName(), newVariation.GetName())
		add(label+" / "+l.MustLocalize(locale.NotificationFeatureDescription),
			oldVariation.GetDescription(), newVariation.GetDescription())
		add(label+" / "+l.MustLocalize(locale.NotificationFeatureVariationValue),
			oldVariation.GetValue(), newVariation.GetValue())
	}
	oldTargets, newTargets := targetMap(&before.Feature), targetMap(&after.Feature)
	for _, id := range sortedKeys(oldTargets, newTargets) {
		label := variationLabel(&after.Feature, id)
		if newVariations[id] == nil {
			label = variationLabel(&before.Feature, id)
		}
		for _, change := range []struct {
			template string
			count    int
		}{
			{locale.NotificationFeatureTargetAdded, countFeatureValuesAdded(newTargets[id], oldTargets[id])},
			{locale.NotificationFeatureTargetRemoved, countFeatureValuesAdded(oldTargets[id], newTargets[id])},
		} {
			if change.count > 0 {
				lines = append(lines, "• "+l.MustLocalizeWithTemplate(change.template,
					featureChangeValue(label), strconv.Itoa(change.count)))
			}
		}
	}
	if len(lines) > maxFeatureChanges {
		lines = append(lines[:maxFeatureChanges], l.MustLocalize(locale.NotificationFeatureChangesOmitted))
	}
	return strings.Join(lines, "\n")
}

// Render strategy leaves separately so unchanged variation IDs cannot hide
// rollout weights or audience settings behind the display limit.
func addFeatureStrategyChanges(
	label string,
	before, after *featureproto.Strategy,
	l locale.Localizer,
	resolveVariation func(string, bool) string,
	add func(string, interface{}, interface{}),
) {
	oldRollout, newRollout := before.GetRolloutStrategy(), after.GetRolloutStrategy()
	oldAudience, newAudience := oldRollout.GetAudience(), newRollout.GetAudience()
	var oldPercentage, newPercentage interface{}
	if oldAudience != nil {
		oldPercentage = oldAudience.Percentage
	}
	if newAudience != nil {
		newPercentage = newAudience.Percentage
	}
	add(label+" / "+l.MustLocalize(locale.NotificationFeatureAudiencePercentage), oldPercentage, newPercentage)
	addFeatureVariationChange(label+" / "+l.MustLocalize(locale.NotificationFeatureAudienceDefaultVariation),
		oldAudience.GetDefaultVariation(), newAudience.GetDefaultVariation(), resolveVariation, add)
	var oldType, newType interface{}
	if before != nil {
		oldType = before.Type.String()
	}
	if after != nil {
		newType = after.Type.String()
	}
	add(label+" / "+l.MustLocalize(locale.NotificationFeatureStrategyType), oldType, newType)
	addFeatureVariationChange(label+" / "+l.MustLocalize(locale.Variation),
		before.GetFixedStrategy().GetVariation(), after.GetFixedStrategy().GetVariation(), resolveVariation, add)
	oldWeights, newWeights := featureRolloutWeights(oldRollout), featureRolloutWeights(newRollout)
	for _, id := range sortedKeys(oldWeights, newWeights) {
		var oldWeight, newWeight interface{}
		if weight, ok := oldWeights[id]; ok {
			oldWeight = weight
		}
		if weight, ok := newWeights[id]; ok {
			newWeight = weight
		}
		weightLabel := label + " / " + l.MustLocalize(locale.NotificationFeatureRolloutWeight) +
			" (" + featureChangeLabel(resolveVariation(id, false)) + ")"
		add(weightLabel, oldWeight, newWeight)
	}
	oldPositions := featureRolloutPositions(oldRollout, newWeights)
	newPositions := featureRolloutPositions(newRollout, oldWeights)
	for _, id := range sortedKeys(oldPositions, newPositions) {
		orderLabel := label + " / " + l.MustLocalize(locale.NotificationFeatureRolloutOrder) +
			" (" + featureChangeLabel(resolveVariation(id, false)) + ")"
		add(orderLabel, oldPositions[id], newPositions[id])
	}
}

// Compare the reference IDs before resolving display labels. Renaming a
// variation must not look like a change to an unchanged strategy reference.
func addFeatureVariationChange(
	label, beforeID, afterID string,
	resolveVariation func(string, bool) string,
	add func(string, interface{}, interface{}),
) {
	if beforeID == afterID {
		return
	}
	oldLabel, newLabel := resolveVariation(beforeID, true), resolveVariation(afterID, false)
	if featureChangeValue(oldLabel) == featureChangeValue(newLabel) {
		// Identical or equally truncated labels must still reveal an ID switch.
		oldLabel, newLabel = beforeID+" ("+oldLabel+")", afterID+" ("+newLabel+")"
	}
	add(label, oldLabel, newLabel)
}

// Keep context labels compact and single-line, leaving room for changed values.
func featureChangeLabel(value string) string {
	if runes := []rune(value); len(runes) > maxFeatureChangeLabelRunes {
		value = string(runes[:maxFeatureChangeLabelRunes]) + "…"
	}
	return strings.TrimSuffix(strings.TrimPrefix(featureChangeValue(value), "\""), "\"")
}

func featureRolloutWeights(rollout *featureproto.RolloutStrategy) map[string]int32 {
	weights := make(map[string]int32)
	for _, variation := range rollout.GetVariations() {
		if variation != nil {
			weights[variation.Variation] = variation.Weight
		}
	}
	return weights
}

func featureRolloutPositions(rollout *featureproto.RolloutStrategy, shared map[string]int32) map[string]int {
	positions := make(map[string]int)
	for _, variation := range rollout.GetVariations() {
		if variation == nil {
			continue
		}
		if _, ok := shared[variation.Variation]; ok {
			positions[variation.Variation] = len(positions) + 1
		}
	}
	return positions
}

// Compare rules and clauses before shortening values. Serializing a complete
// rule can otherwise use the entire display budget on unchanged IDs/strategy.
func addFeatureRuleChanges(
	before, after []*featureproto.Rule,
	l locale.Localizer,
	resolveVariation func(string, bool) string,
	add func(string, interface{}, interface{}),
	emit func(string, string),
) {
	oldRules, newRules := featureItemsByID(before), featureItemsByID(after)
	for _, id := range sortedKeys(oldRules, newRules) {
		oldRule, newRule := oldRules[id], newRules[id]
		label := l.MustLocalize(locale.Rule) + " (" + slackEscape(limitChangeValue(id)) + ")"
		if oldRule == nil || newRule == nil {
			// Whole-item changes get one line; detailed fields belong to updates.
			add(l.MustLocalize(locale.Rule), featureItemID(oldRule), featureItemID(newRule))
			continue
		}
		addFeatureStrategyChanges(label+" / "+l.MustLocalize(locale.RuleStrategy),
			oldRule.GetStrategy(), newRule.GetStrategy(), l, resolveVariation, add)
		oldClauses := featureItemsByID(oldRule.GetClauses())
		newClauses := featureItemsByID(newRule.GetClauses())
		for _, clauseID := range sortedKeys(oldClauses, newClauses) {
			oldClause, newClause := oldClauses[clauseID], newClauses[clauseID]
			clauseLabel := label + " / " + l.MustLocalize(locale.RuleCondition) +
				" (" + slackEscape(limitChangeValue(clauseID)) + ")"
			if oldClause == nil || newClause == nil {
				add(label+" / "+l.MustLocalize(locale.RuleCondition),
					featureItemID(oldClause), featureItemID(newClause))
				continue
			}
			add(clauseLabel+" / "+l.MustLocalize(locale.RuleAttribute),
				oldClause.GetAttribute(), newClause.GetAttribute())
			add(clauseLabel+" / "+l.MustLocalize(locale.RuleOperator),
				oldClause.GetOperator().String(), newClause.GetOperator().String())
			// Clause values can contain personal data. Only report set-difference
			// counts, including replacements that keep the same total.
			removed := countFeatureValuesAdded(featureValueSet(oldClause.GetValues()), featureValueSet(newClause.GetValues()))
			added := countFeatureValuesAdded(featureValueSet(newClause.GetValues()), featureValueSet(oldClause.GetValues()))
			if added+removed > 0 {
				emit(clauseLabel+" / "+featureChangeLabel(newClause.GetAttribute()),
					l.MustLocalizeWithTemplate(locale.NotificationFeatureClauseValueCountsTemplate,
						strconv.Itoa(added), strconv.Itoa(removed)))
			}
		}
	}
	// Compare relative priority among surviving rules. Insertions/deletions
	// alone do not change their relative order, but may accompany a real swap.
	oldPositions := featureItemPositions(before, func(id string) bool { return newRules[id] != nil })
	newPositions := featureItemPositions(after, func(id string) bool { return oldRules[id] != nil })
	for _, id := range sortedKeys(oldPositions, newPositions) {
		label := l.MustLocalize(locale.RulesOrder) + " (" + slackEscape(limitChangeValue(id)) + ")"
		add(label, oldPositions[id], newPositions[id])
	}
}

func featureItemPositions[T interface{ GetId() string }](items []T, include func(string) bool) map[string]int {
	result := make(map[string]int, len(items))
	for _, item := range items {
		if id := item.GetId(); id != "" && include(id) {
			result[id] = len(result) + 1
		}
	}
	return result
}

func featureItemsByID[T interface{ GetId() string }](items []T) map[string]T {
	result := make(map[string]T, len(items))
	for _, item := range items {
		if id := item.GetId(); id != "" {
			result[id] = item
		}
	}
	return result
}

func featureItemID(item interface{ GetId() string }) interface{} {
	if id := item.GetId(); id != "" {
		return id
	}
	return nil
}

func featureValueSet(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

// Missing settings use added/removed wording. Zero and false are real values.
func featureChangeValueMissing(value interface{}) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Interface:
		return v.IsNil()
	case reflect.String:
		return v.Len() == 0
	default:
		return false
	}
}

func featureChangeValue(value interface{}) string {
	// Protobuf entities only contain JSON-compatible values.
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "…"
	}
	return slackEscape(limitChangeValue(strings.TrimSuffix(data.String(), "\n")))
}

func limitChangeValue(value string) string {
	runes := []rune(value)
	if len(runes) > maxFeatureChangeValueRunes {
		return string(runes[:maxFeatureChangeValueRunes]) + "…"
	}
	return value
}

func slackEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(value)
}

func variationMap(feature *featureproto.Feature) map[string]*featureproto.Variation {
	result := make(map[string]*featureproto.Variation)
	for _, variation := range feature.Variations {
		if variation != nil {
			result[variation.Id] = variation
		}
	}
	return result
}

func variationLabel(feature *featureproto.Feature, id string) string {
	for _, variation := range feature.Variations {
		if variation != nil && variation.Id == id {
			if variation.Name != "" {
				return variation.Name + " (" + variation.Value + ")"
			}
			return variation.Value
		}
	}
	return id
}

func variationReference(feature *featureproto.Feature, id string) string {
	label := variationLabel(feature, id)
	if label == id {
		return id
	}
	// Keep the ID visible even when two variations have identical labels.
	return id + " (" + label + ")"
}

func targetMap(feature *featureproto.Feature) map[string]map[string]bool {
	result := make(map[string]map[string]bool)
	for _, target := range feature.Targets {
		if target == nil {
			continue
		}
		if result[target.Variation] == nil {
			result[target.Variation] = make(map[string]bool)
		}
		for _, user := range target.Users {
			result[target.Variation][user] = true
		}
	}
	return result
}

func countFeatureValuesAdded(values, previous map[string]bool) int {
	count := 0
	for value := range values {
		if !previous[value] {
			count++
		}
	}
	return count
}

func sortedKeys[V any](before, after map[string]V) []string {
	keys := make(map[string]bool, len(before)+len(after))
	for key := range before {
		keys[key] = true
	}
	for key := range after {
		keys[key] = true
	}
	result := make([]string, 0, len(keys))
	for key := range keys {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}
