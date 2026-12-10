package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/monkescience/yeet/internal/versionfile"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"go.yaml.in/yaml/v4"
)

type schemaRule struct {
	path    []string
	keyword string
	message func(found violation) string
}

const (
	keywordRequired             = "required"
	keywordEnum                 = "enum"
	keywordConst                = "const"
	keywordType                 = "type"
	keywordMinLength            = "minLength"
	keywordPattern              = "pattern"
	keywordMinItems             = "minItems"
	keywordMaxItems             = "maxItems"
	keywordMinProperties        = "minProperties"
	keywordMinimum              = "minimum"
	keywordPropertyNames        = "propertyNames"
	keywordAdditionalProperties = "additionalProperties"
	keywordUniqueItems          = "uniqueItems"
	keywordNot                  = "not"

	anySegment  = "*"
	releaseNode = "release"

	versionFileEntryDepth = 2

	yamlMergeTag = "!!merge"
)

var schemaRules = slices.Concat(
	[]schemaRule{
		enumRule([]string{"versioning"}),
		emptyRule([]string{"branch"}, keywordMinLength),
		blankRule([]string{"branch"}, keywordPattern),
		enumRule([]string{"provider"}),
		containerRule([]string{"bump_types", "minor", anySegment}, keywordMinLength, "must not contain empty strings"),
		containerRule([]string{"bump_types", "patch", anySegment}, keywordMinLength, "must not contain empty strings"),
		emptyRule([]string{"repository", "remote"}, keywordMinLength),
		blankRule([]string{"repository", anySegment, anySegment}, keywordMinLength),
	},
	changelogRules(nil),
	calVerRules(nil),
	versionFileRules(nil),
	releaseRules(),
	targetRules(),
)

func changelogRules(prefix []string) []schemaRule {
	changelog := append(slices.Clone(prefix), "changelog")
	references := append(slices.Clone(changelog), "references")
	pattern := append(slices.Clone(references), "patterns", anySegment)
	include := append(slices.Clone(changelog), "include")
	section := append(slices.Clone(changelog), "sections", anySegment)

	return []schemaRule{
		emptyRule(append(slices.Clone(changelog), "file"), keywordMinLength),
		emptyRule(include, keywordMinItems),
		containerRule(append(slices.Clone(include), anySegment), keywordMinLength, "must not contain empty strings"),
		duplicateFieldRule(include),
		containerRule(
			append(slices.Clone(include), anySegment),
			keywordNot,
			"must not contain \"breaking\" because breaking changes are included automatically",
		),
		keysRule(append(slices.Clone(changelog), "sections")),
		blankRule(section, keywordMinLength),
		blankRule(section, keywordPattern),
		{
			path:    slices.Clone(section),
			keyword: keywordNot,
			message: func(found violation) string {
				return dotted(found.location) + " " + changelogHeadingProblem(scalar(found.value))
			},
		},
		{
			path:    slices.Clone(section),
			keyword: keywordType,
			message: func(found violation) string {
				return dotted(found.location) + " must be a string"
			},
		},
		indexedRule(append(slices.Clone(pattern), "pattern"), keywordMinLength, "must not be empty"),
		indexedRule(append(slices.Clone(pattern), "pattern"), keywordRequired, "must not be empty"),
		indexedRule(append(slices.Clone(pattern), "url"), keywordType, "must be a string"),
		keysRule(append(slices.Clone(references), "footers")),
	}
}

func calVerRules(prefix []string) []schemaRule {
	return []schemaRule{
		emptyRule(append(slices.Clone(prefix), "calver", "format"), keywordMinLength),
	}
}

func versionFileRules(prefix []string) []schemaRule {
	entry := append(slices.Clone(prefix), "version_files", anySegment)
	format := append(slices.Clone(entry), "format")
	pointer := append(slices.Clone(entry), "json_pointer")

	return []schemaRule{
		containerRule(append(slices.Clone(entry), "path"), keywordMinLength, "must not contain empty paths"),
		containerRule(append(slices.Clone(entry), "path"), keywordRequired, "must not contain empty paths"),
		{
			path:    slices.Clone(format),
			keyword: keywordEnum,
			message: func(found violation) string {
				return fmt.Sprintf(
					"%s format must be %s, got %q",
					container(found.location, versionFileEntryDepth),
					orList(enumValues(found)),
					scalar(found.value),
				)
			},
		},
		containerRule(format, keywordRequired, "format is required"),
		containerRule(pointer, keywordRequired, "json_pointer is required for format "+strconv.Quote(
			string(VersionFileFormatJSON),
		)),
		{
			path:    slices.Clone(pointer),
			keyword: keywordPattern,
			message: func(found violation) string {
				_, err := versionfile.NewLocation(versionfile.FormatJSON, scalar(found.value))

				pointerErr, ok := errors.AsType[*versionfile.JSONPointerError](err)
				if !ok {
					return container(found.location, versionFileEntryDepth) + " json_pointer is malformed"
				}

				problem := "contains invalid escape"
				if pointerErr.Reason == versionfile.JSONPointerMissingSlash {
					problem = "must start with /"
				}

				return fmt.Sprintf("%s json_pointer: %s", container(found.location, versionFileEntryDepth), problem)
			},
		},
		containerRule(entry, keywordNot, "json_pointer requires format "+strconv.Quote(
			string(VersionFileFormatJSON),
		)),
	}
}

func releaseRules() []schemaRule {
	labels := []string{releaseNode, "labels"}
	extra := append(slices.Clone(labels), "extra")
	reviewers := []string{releaseNode, "reviewers"}

	return slices.Concat(
		labelRules(append(slices.Clone(labels), "pending")),
		labelRules(append(slices.Clone(labels), "tagged")),
		entryRules(extra, "must not contain blank labels", "release.labels.extra entry"),
		[]schemaRule{
			{
				path:    slices.Clone(extra),
				keyword: keywordUniqueItems,
				message: func(found violation) string {
					return fmt.Sprintf(
						"release.labels.extra entry %q duplicates release.labels.extra",
						duplicateValue(found),
					)
				},
			},
			enumRule([]string{releaseNode, "auto_merge_mode"}),
			enumRule([]string{releaseNode, "auto_merge_method"}),
			{
				path:    []string{releaseNode, "pr_body_max_length"},
				keyword: keywordMinimum,
				message: func(found violation) string {
					return "release.pr_body_max_length must not be negative, got " + scalar(found.value)
				},
			},
		},
		entryRules(reviewers, "must not contain empty strings", "release.reviewers entry"),
		[]schemaRule{duplicateFieldRule(reviewers)},
		releaseChannelRules(),
	)
}

func releaseChannelRules() []schemaRule {
	channels := []string{releaseNode, "channels"}
	channel := append(slices.Clone(channels), anySegment)

	return []schemaRule{
		keysRule(channels),
		emptyRule(append(slices.Clone(channel), "branch"), keywordMinLength),
		emptyRule(append(slices.Clone(channel), "branch"), keywordRequired),
		emptyRule(append(slices.Clone(channel), "prerelease"), keywordMinLength),
		emptyRule(append(slices.Clone(channel), "prerelease"), keywordRequired),
		blankRule(append(slices.Clone(channel), "changelog_file"), keywordMinLength),
	}
}

func targetRules() []schemaRule {
	targets := []string{"targets"}
	target := append(slices.Clone(targets), anySegment)
	includes := append(slices.Clone(target), "includes")

	return slices.Concat(
		[]schemaRule{
			emptyRule(targets, keywordMinProperties),
			emptyRule(targets, keywordRequired),
			{
				path:    slices.Clone(targets),
				keyword: keywordPropertyNames,
				message: func(violation) string { return "target IDs must be unique and non-empty" },
			},
			targetTypeRule(keywordConst),
			targetTypeRule(keywordRequired),
			emptyRule(append(slices.Clone(target), "tag_prefix"), keywordMinLength),
			emptyRule(append(slices.Clone(target), "tag_prefix"), keywordRequired),
			enumRule(append(slices.Clone(target), "versioning")),
		},
		calVerRules(target),
		changelogRules(target),
		versionFileRules(target),
		[]schemaRule{
			emptyRule(append(slices.Clone(target), "path"), keywordMinLength),
			emptyRule(append(slices.Clone(target), "path"), keywordRequired),
			{
				path:    append(slices.Clone(target), "exclude_paths"),
				keyword: keywordMaxItems,
				message: func(found violation) string {
					return fmt.Sprintf("%s requires %s.path", dotted(found.location), container(found.location, 1))
				},
			},
			containerRule(
				append(slices.Clone(target), "exclude_paths", anySegment),
				keywordMinLength,
				"contains must not be empty",
			),
			emptyRule(includes, keywordMinItems),
			emptyRule(includes, keywordRequired),
			{
				path:    append(slices.Clone(includes), anySegment),
				keyword: keywordMinLength,
				message: func(found violation) string {
					return fmt.Sprintf(
						"%s entry %q does not refer to a defined target",
						container(found.location, 1),
						scalar(found.value),
					)
				},
			},
			duplicateFieldRule(includes),
		},
	)
}

func labelRules(path []string) []schemaRule {
	blank := func(found violation) string { return dotted(found.location) + " must not be blank" }

	return []schemaRule{
		{path: slices.Clone(path), keyword: keywordMinLength, message: blank},
		{path: slices.Clone(path), keyword: keywordRequired, message: blank},
		{
			path:    slices.Clone(path),
			keyword: keywordPattern,
			message: func(found violation) string {
				value := scalar(found.value)
				if strings.TrimSpace(value) == "" {
					return blank(found)
				}

				return dotted(found.location) + " " + strconv.Quote(value) +
					" must not have leading or trailing whitespace"
			},
		},
	}
}

func entryRules(path []string, blankSuffix, entryPrefix string) []schemaRule {
	item := append(slices.Clone(path), anySegment)
	blank := containerRule(item, keywordMinLength, blankSuffix)

	return []schemaRule{
		blank,
		{
			path:    slices.Clone(item),
			keyword: keywordPattern,
			message: func(found violation) string {
				value := scalar(found.value)
				if strings.TrimSpace(value) == "" {
					return blank.message(found)
				}

				return entryPrefix + " " + strconv.Quote(value) +
					" must not have leading or trailing whitespace"
			},
		},
	}
}

func duplicateFieldRule(path []string) schemaRule {
	return schemaRule{
		path:    slices.Clone(path),
		keyword: keywordUniqueItems,
		message: func(found violation) string {
			return fmt.Sprintf("%s contains duplicate %q", dotted(found.location), duplicateValue(found))
		},
	}
}

func enumRule(path []string) schemaRule {
	return schemaRule{
		path:    slices.Clone(path),
		keyword: keywordEnum,
		message: func(found violation) string {
			return fmt.Sprintf(
				"%s must be %s, got %q",
				dotted(found.location),
				orList(enumValues(found)),
				scalar(found.value),
			)
		},
	}
}

func targetTypeRule(keyword string) schemaRule {
	return schemaRule{
		path:    []string{"targets", anySegment, "type"},
		keyword: keyword,
		message: func(found violation) string {
			return fmt.Sprintf(
				"%s must be %q or %q, got %q",
				dotted(found.location),
				TargetTypePath,
				TargetTypeDerived,
				scalar(found.value),
			)
		},
	}
}

func emptyRule(path []string, keyword string) schemaRule {
	return schemaRule{
		path:    slices.Clone(path),
		keyword: keyword,
		message: func(found violation) string { return dotted(found.location) + " must not be empty" },
	}
}

func blankRule(path []string, keyword string) schemaRule {
	return schemaRule{
		path:    slices.Clone(path),
		keyword: keyword,
		message: func(found violation) string { return dotted(found.location) + " must not be blank" },
	}
}

func keysRule(path []string) schemaRule {
	return schemaRule{
		path:    slices.Clone(path),
		keyword: keywordPropertyNames,
		message: func(found violation) string { return dotted(found.location) + " keys must not be empty" },
	}
}

func indexedRule(path []string, keyword, suffix string) schemaRule {
	return schemaRule{
		path:    slices.Clone(path),
		keyword: keyword,
		message: func(found violation) string { return indexed(found.location) + " " + suffix },
	}
}

func containerRule(path []string, keyword, suffix string) schemaRule {
	depth := 0

	for index := len(path) - 1; index >= 0 && path[index] != anySegment; index-- {
		depth++
	}

	return schemaRule{
		path:    slices.Clone(path),
		keyword: keyword,
		message: func(found violation) string {
			return container(found.location, depth+1) + " " + suffix
		},
	}
}

func (r schemaRule) matches(found violation) bool {
	if r.keyword != found.keyword || len(r.path) != len(found.location) {
		return false
	}

	for index, segment := range r.path {
		if segment != anySegment && segment != found.location[index] {
			return false
		}
	}

	return true
}

func keywordOf(errorKind jsonschema.ErrorKind) string {
	if _, isNot := errorKind.(*kind.Not); isNot {
		return keywordNot
	}

	path := errorKind.KeywordPath()
	if len(path) == 0 {
		return ""
	}

	return path[len(path)-1]
}

func enumValues(found violation) []string {
	enum, isEnum := found.detail.(*kind.Enum)
	if !isEnum {
		return nil
	}

	values := make([]string, 0, len(enum.Want))
	for _, want := range enum.Want {
		values = append(values, scalar(want))
	}

	return values
}

func duplicateValue(found violation) string {
	duplicates, isUnique := found.detail.(*kind.UniqueItems)
	if !isUnique {
		return ""
	}

	items, isArray := found.value.([]any)
	if !isArray || duplicates.Duplicates[1] >= len(items) {
		return ""
	}

	return scalar(items[duplicates.Duplicates[1]])
}

func fallbackMessage(found violation) string {
	if len(found.location) == 0 {
		return "config does not match the config schema"
	}

	return indexed(found.location) + " does not match the config schema"
}

type nonStringMapKey struct {
	text  string
	exact bool
}

func nonStringMapKeysMessage(location []string, rawMap map[any]any, doc *yaml.Node) string {
	entries := nonStringYAMLMapKeys(doc, location)
	if len(entries) == 0 {
		entries = fallbackNonStringMapKeys(rawMap)
	}

	slices.SortFunc(entries, func(left, right nonStringMapKey) int {
		return strings.Compare(left.text, right.text)
	})

	containerName := schemaContainer(location)
	if len(entries) == 0 {
		return containerName + " contains non-string keys (YAML map keys must be strings, quote them as strings)"
	}

	if len(entries) == 1 {
		if entries[0].exact {
			return fmt.Sprintf(
				"%s contains non-string key %s (YAML map keys must be strings, quote it as %q)",
				containerName,
				entries[0].text,
				entries[0].text,
			)
		}

		return fmt.Sprintf(
			"%s contains non-string key %s (YAML map keys must be strings, quote it as a string)",
			containerName,
			entries[0].text,
		)
	}

	keys := make([]string, len(entries))
	for index, entry := range entries {
		keys[index] = entry.text
	}

	return fmt.Sprintf(
		"%s contains non-string keys %s (YAML map keys must be strings, quote them as strings)",
		containerName,
		strings.Join(keys, ", "),
	)
}

func nonStringYAMLMapKeys(doc *yaml.Node, location []string) []nonStringMapKey {
	mapping := yamlNodeAt(doc, location)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}

	var keys []nonStringMapKey

	if !collectNonStringYAMLMapKeys(
		mapping,
		make(map[*yaml.Node]struct{}),
		make(map[string]struct{}),
		&keys,
	) {
		return nil
	}

	return keys
}

func collectNonStringYAMLMapKeys(
	mapping *yaml.Node,
	visited map[*yaml.Node]struct{},
	seen map[string]struct{},
	keys *[]nonStringMapKey,
) bool {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return true
	}

	if _, ok := visited[mapping]; ok {
		return true
	}

	visited[mapping] = struct{}{}

	if !collectDirectNonStringYAMLMapKeys(mapping, seen, keys) {
		return false
	}

	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keyNode := resolveYAMLAlias(mapping.Content[i])
		if keyNode == nil || keyNode.ShortTag() != yamlMergeTag {
			continue
		}

		for _, source := range yamlMergeSources(mapping.Content[i+1]) {
			if !collectNonStringYAMLMapKeys(source, visited, seen, keys) {
				return false
			}
		}
	}

	return true
}

func collectDirectNonStringYAMLMapKeys(
	mapping *yaml.Node,
	seen map[string]struct{},
	keys *[]nonStringMapKey,
) bool {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keyNode := resolveYAMLAlias(mapping.Content[i])
		if keyNode == nil {
			continue
		}

		if keyNode.Kind != yaml.ScalarNode {
			return false
		}

		tag := keyNode.ShortTag()
		if tag == yamlMergeTag {
			continue
		}

		dedupe := tag + "\x00" + keyNode.Value
		if _, exists := seen[dedupe]; exists {
			continue
		}

		seen[dedupe] = struct{}{}

		if tag == "!!str" {
			continue
		}

		if keyNode.Value == "" {
			*keys = append(*keys, nonStringMapKey{text: "null", exact: false})

			continue
		}

		*keys = append(*keys, nonStringMapKey{text: keyNode.Value, exact: true})
	}

	return true
}

func yamlMergeSources(node *yaml.Node) []*yaml.Node {
	merged := resolveYAMLAlias(node)
	if merged == nil {
		return nil
	}

	rawSources := []*yaml.Node{merged}
	if merged.Kind == yaml.SequenceNode {
		rawSources = merged.Content
	}

	sources := make([]*yaml.Node, 0, len(rawSources))
	for _, rawSource := range rawSources {
		source := resolveYAMLAlias(rawSource)
		if source != nil && source.Kind == yaml.MappingNode {
			sources = append(sources, source)
		}
	}

	return sources
}

func fallbackNonStringMapKeys(rawMap map[any]any) []nonStringMapKey {
	keys := make([]nonStringMapKey, 0, len(rawMap))

	for key := range rawMap {
		if _, isString := key.(string); isString {
			continue
		}

		keys = append(keys, nonStringMapKey{text: formatNonStringMapKey(key), exact: false})
	}

	return keys
}

func yamlNodeAt(doc *yaml.Node, location []string) *yaml.Node {
	if doc == nil || doc.Kind == 0 {
		return nil
	}

	current := doc
	if current.Kind == yaml.DocumentNode {
		if len(current.Content) == 0 {
			return nil
		}

		current = current.Content[0]
	}

	current = resolveYAMLAlias(current)

	for _, segment := range location {
		current = stepYAMLNode(current, segment)
		if current == nil {
			return nil
		}
	}

	return current
}

func stepYAMLNode(node *yaml.Node, segment string) *yaml.Node {
	if node == nil {
		return nil
	}

	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			keyNode := resolveYAMLAlias(node.Content[i])
			if keyNode != nil && keyNode.Kind == yaml.ScalarNode && keyNode.ShortTag() == "!!str" && keyNode.Value == segment {
				return resolveYAMLAlias(node.Content[i+1])
			}
		}

		return stepMergedYAMLNode(node, segment)
	}

	if node.Kind == yaml.SequenceNode {
		index, err := strconv.Atoi(segment)
		if err != nil || index < 0 || index >= len(node.Content) {
			return nil
		}

		return resolveYAMLAlias(node.Content[index])
	}

	return nil
}

func stepMergedYAMLNode(node *yaml.Node, segment string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode := resolveYAMLAlias(node.Content[i])
		if keyNode == nil || keyNode.ShortTag() != yamlMergeTag {
			continue
		}

		for _, source := range yamlMergeSources(node.Content[i+1]) {
			if value := stepYAMLNode(source, segment); value != nil {
				return value
			}
		}
	}

	return nil
}

func resolveYAMLAlias(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}

	return node
}

func formatNonStringMapKey(key any) string {
	switch typed := key.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(typed)
	default:
		return fmt.Sprint(key)
	}
}

func additionalPropertiesMessage(found violation) string {
	properties, ok := found.detail.(*kind.AdditionalProperties)
	if !ok || len(properties.Properties) == 0 {
		return "config contains an unknown field"
	}

	fields := slices.Clone(properties.Properties)
	slices.Sort(fields)

	if len(fields) == 1 {
		return fmt.Sprintf("%s contains unknown field %q", schemaContainer(found.location), fields[0])
	}

	quoted := make([]string, len(fields))
	for index, field := range fields {
		quoted[index] = strconv.Quote(field)
	}

	return fmt.Sprintf("%s contains unknown fields %s", schemaContainer(found.location), strings.Join(quoted, ", "))
}

func dotted(location []string) string {
	return strings.Join(location, ".")
}

func container(location []string, depth int) string {
	if depth >= len(location) {
		return dotted(location)
	}

	return dotted(location[:len(location)-depth])
}

func indexed(location []string) string {
	rendered := strings.Builder{}

	for _, segment := range location {
		_, err := strconv.Atoi(segment)
		if err == nil {
			rendered.WriteString("[" + segment + "]")

			continue
		}

		if rendered.Len() > 0 {
			rendered.WriteString(".")
		}

		rendered.WriteString(segment)
	}

	return rendered.String()
}

func orList(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, strconv.Quote(value))
	}

	const pair = 2

	switch len(quoted) {
	case 0:
		return ""
	case 1:
		return quoted[0]
	case pair:
		return quoted[0] + " or " + quoted[1]
	default:
		return strings.Join(quoted[:len(quoted)-1], ", ") + ", or " + quoted[len(quoted)-1]
	}
}

func scalar(value any) string {
	text, isString := value.(string)
	if isString {
		return text
	}

	if value == nil {
		return ""
	}

	return fmt.Sprint(value)
}

func schemaContainer(location []string) string {
	if len(location) == 0 {
		return "config"
	}

	return indexed(location)
}
