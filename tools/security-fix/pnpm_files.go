package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// overridesInWorkspace says where the pins go. pnpm reads overrides from
// pnpm-workspace.yaml from 10.5, but not while package.json has a pnpm
// field, so the file that already takes effect is used.
func overridesInWorkspace(manifest map[string]any, hasWorkspace bool, pnpm version) bool {
	if !hasWorkspace || pnpm.less(pnpmWorkspaceOverrides) {
		return false
	}
	_, inManifest := manifest["pnpm"]
	return !inManifest
}

// workspaceOverrides reads the overrides of pnpm-workspace.yaml.
func workspaceOverrides(text string) (map[string]string, error) {
	var file struct {
		Overrides map[string]string `yaml:"overrides"`
	}
	if err := yaml.Unmarshal([]byte(text), &file); err != nil {
		return nil, fmt.Errorf("pnpm-workspace.yaml cannot be read")
	}
	return file.Overrides, nil
}

// upsertWorkspaceOverrides writes the overrides block of pnpm-workspace.yaml
// and leaves every other line as it was. The result must read back as the
// same document with only the overrides changed, which refuses, for example,
// a block that defines an anchor another key uses.
func upsertWorkspaceOverrides(text string, values map[string]string) (string, error) {
	updated, err := spliceWorkspaceOverrides(text, values)
	if err != nil {
		return "", err
	}
	var before, after map[string]any
	if err := yaml.Unmarshal([]byte(text), &before); err != nil {
		return "", fmt.Errorf("pnpm-workspace.yaml cannot be read")
	}
	if err := yaml.Unmarshal([]byte(updated), &after); err != nil {
		return "", fmt.Errorf("pnpm-workspace.yaml cannot be rewritten without breaking it")
	}
	got, err := workspaceOverrides(updated)
	if err != nil || !reflect.DeepEqual(got, values) {
		return "", fmt.Errorf("pnpm-workspace.yaml cannot be rewritten without breaking it")
	}
	delete(before, "overrides")
	delete(after, "overrides")
	if len(before) != len(after) || (len(before) > 0 && !reflect.DeepEqual(before, after)) {
		return "", fmt.Errorf("pnpm-workspace.yaml cannot be rewritten without changing other settings")
	}
	return updated, nil
}

func spliceWorkspaceOverrides(text string, values map[string]string) (string, error) {
	block, err := overridesBlock(values)
	if err != nil {
		return "", err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", fmt.Errorf("pnpm-workspace.yaml cannot be read")
	}
	if strings.TrimSpace(text) == "" || len(doc.Content) == 0 {
		return block, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return "", fmt.Errorf("pnpm-workspace.yaml is not a mapping")
	}
	// The block is spliced in by line, which a flow-style root such as
	// {packages: [a], overrides: {}} does not have.
	if root.Style&yaml.FlowStyle != 0 {
		return "", fmt.Errorf("pnpm-workspace.yaml is written in flow style")
	}
	// The block is written at column one, outside an indented root.
	if root.Column != 1 {
		return "", fmt.Errorf("pnpm-workspace.yaml has an indented root")
	}
	lines := strings.SplitAfter(text, "\n")
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "overrides" {
			continue
		}
		start := root.Content[i].Line - 1
		end := len(lines)
		if i+2 < len(root.Content) {
			end = root.Content[i+2].Line - 1
		}
		// Blank lines and comments before the next key stay with it.
		for end > start+1 {
			trimmed := strings.TrimSpace(lines[end-1])
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				break
			}
			end--
		}
		return strings.Join(lines[:start], "") + block + strings.Join(lines[end:], ""), nil
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + block, nil
}

func overridesBlock(values map[string]string) (string, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, key := range sortedKeys(stringSet(values)) {
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: values[key]})
	}
	doc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "overrides"}, mapping,
	}}
	var buf strings.Builder
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// manifestOverrides reads pnpm.overrides of package.json.
func manifestOverrides(manifest map[string]any) map[string]string {
	settings, _ := manifest["pnpm"].(map[string]any)
	raw, _ := settings["overrides"].(map[string]any)
	out := map[string]string{}
	for key, value := range raw {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}

// upsertManifestOverrides writes pnpm.overrides into package.json and leaves
// the rest of the text as it was.
func upsertManifestOverrides(text string, values map[string]string) (string, error) {
	open := strings.Index(text, "{")
	if open < 0 {
		return "", fmt.Errorf("package.json is not an object")
	}
	start, end, ok, err := memberSpan(text, open, "pnpm")
	if err != nil {
		return "", err
	}
	if !ok {
		return appendMember(text, open, "pnpm", "{\n    \"overrides\": "+marshalObject(values, "    ")+"\n  }")
	}
	if text[start] != '{' {
		return "", fmt.Errorf("package.json pnpm is not an object")
	}
	oStart, oEnd, ok, err := memberSpan(text, start, "overrides")
	if err != nil {
		return "", err
	}
	if ok {
		if text[oStart] != '{' {
			return "", fmt.Errorf("package.json pnpm.overrides is not an object")
		}
		return text[:oStart] + marshalObject(values, "    ") + text[oEnd:], nil
	}
	comma := ","
	if strings.TrimSpace(text[start+1:end-1]) == "" {
		comma = ""
	}
	return text[:start+1] + "\n    \"overrides\": " + marshalObject(values, "    ") + comma + text[start+1:], nil
}

// setDependencySpec writes one spec in a package.json section and leaves the
// rest of the text as it was. pnpm update would also sort the keys.
func setDependencySpec(text, section, name, spec string) (string, error) {
	open := strings.Index(text, "{")
	if open < 0 {
		return "", fmt.Errorf("package.json is not an object")
	}
	start, _, ok, err := memberSpan(text, open, section)
	if err != nil || !ok || text[start] != '{' {
		return "", fmt.Errorf("package.json has no %s object", section)
	}
	vStart, vEnd, ok, err := memberSpan(text, start, name)
	if err != nil || !ok || text[vStart] != '"' {
		return "", fmt.Errorf("package.json %s has no spec for %s", section, name)
	}
	return text[:vStart] + jsonText(spec) + text[vEnd:], nil
}

// memberSpan finds the value of key directly inside the JSON object that
// opens at open, and returns where it starts and ends.
func memberSpan(text string, open int, key string) (int, int, bool, error) {
	depth := 0
	for j := open; j < len(text); j++ {
		switch text[j] {
		case '"':
			end, err := stringEnd(text, j)
			if err != nil {
				return 0, 0, false, err
			}
			if depth == 1 {
				rest := strings.TrimLeft(text[end:], " \t\r\n")
				var member string
				if strings.HasPrefix(rest, ":") && json.Unmarshal([]byte(text[j:end]), &member) == nil && member == key {
					valueAt := len(text) - len(strings.TrimLeft(rest[1:], " \t\r\n"))
					valueEnd, err := valueEnd(text, valueAt)
					return valueAt, valueEnd, err == nil, err
				}
			}
			j = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return 0, 0, false, nil
			}
		}
	}
	return 0, 0, false, fmt.Errorf("package.json is not closed")
}

func stringEnd(text string, start int) (int, error) {
	for j := start + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case '"':
			return j + 1, nil
		}
	}
	return 0, fmt.Errorf("package.json has an unclosed string")
}

func valueEnd(text string, start int) (int, error) {
	if start >= len(text) {
		return 0, fmt.Errorf("package.json ends early")
	}
	switch text[start] {
	case '"':
		return stringEnd(text, start)
	case '{', '[':
		depth := 0
		for j := start; j < len(text); j++ {
			switch text[j] {
			case '"':
				end, err := stringEnd(text, j)
				if err != nil {
					return 0, err
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1, nil
				}
			}
		}
		return 0, fmt.Errorf("package.json is not closed")
	default:
		j := start
		for j < len(text) && !strings.ContainsRune(",}] \t\r\n", rune(text[j])) {
			j++
		}
		return j, nil
	}
}

// appendMember adds a member at the end of the object that opens at open.
func appendMember(text string, open int, key, encoded string) (string, error) {
	end, err := valueEnd(text, open)
	if err != nil {
		return "", err
	}
	closeBrace := end - 1
	prefix := strings.TrimRight(text[:closeBrace], " \t\r\n")
	comma := ","
	if strings.HasSuffix(prefix, "{") || strings.HasSuffix(prefix, ",") {
		comma = ""
	}
	return prefix + comma + "\n  " + jsonText(key) + ": " + encoded + "\n" + text[closeBrace:], nil
}

// marshalObject writes a sorted string object whose closing brace is at
// indent, one member per line.
func marshalObject(values map[string]string, indent string) string {
	keys := sortedKeys(stringSet(values))
	var buf strings.Builder
	buf.WriteString("{\n")
	for i, key := range keys {
		buf.WriteString(indent + "  " + jsonText(key) + ": " + jsonText(values[key]))
		if i < len(keys)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString(indent + "}")
	return buf.String()
}

// jsonText encodes a JSON string as pnpm writes it: ">" in an override key
// stays as it is, not \u003e.
func jsonText(value string) string {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return strings.TrimSuffix(buf.String(), "\n")
}
