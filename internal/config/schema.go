package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"go.yaml.in/yaml/v4"

	yeet "github.com/monkescience/yeet"
)

const schemaID = "https://raw.githubusercontent.com/monkescience/yeet/main/yeet.schema.json"

type loadedSchema struct {
	schema   *jsonschema.Schema
	document map[string]any
}

var loadedConfigSchema = sync.OnceValues(func() (loadedSchema, error) {
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(yeet.ConfigSchema))
	if err != nil {
		return loadedSchema{}, fmt.Errorf("decode embedded config schema: %w", err)
	}

	compiler := jsonschema.NewCompiler()

	err = compiler.AddResource(schemaID, document)
	if err != nil {
		return loadedSchema{}, fmt.Errorf("register embedded config schema: %w", err)
	}

	schema, err := compiler.Compile(schemaID)
	if err != nil {
		return loadedSchema{}, fmt.Errorf("compile embedded config schema: %w", err)
	}

	rootDoc, _ := document.(map[string]any)

	return loadedSchema{schema: schema, document: rootDoc}, nil
})

func compiledSchema() (*jsonschema.Schema, error) {
	loaded, err := loadedConfigSchema()
	if err != nil {
		return nil, err
	}

	return loaded.schema, nil
}

type schemaNode struct {
	location  []string
	schemaURL string
}

type violation struct {
	location  []string
	schemaURL string
	keyword   string
	detail    jsonschema.ErrorKind
	value     any
}

func validateAgainstSchema(instance any, doc *yaml.Node) error {
	loaded, err := loadedConfigSchema()
	if err != nil {
		return err
	}

	err = loaded.schema.Validate(instance)
	if err == nil {
		return nil
	}

	validationErr, ok := errors.AsType[*jsonschema.ValidationError](err)
	if !ok {
		return InvalidWithCausef(err, "config does not match the config schema")
	}

	violations := collectViolations(validationErr, instance, schemaNode{})
	if len(violations) == 0 {
		return nil
	}

	primary, deferred := splitAdditionalPropertyViolations(violations)
	if len(primary) > 0 {
		return Invalidf("%s", describeViolations(primary, doc, loaded.document))
	}

	return deferredValidationError(describeViolations(deferred, doc, loaded.document))
}

func splitAdditionalPropertyViolations(violations []violation) ([]violation, []violation) {
	primary := make([]violation, 0, len(violations))
	deferred := make([]violation, 0, len(violations))

	for _, violation := range violations {
		if violation.keyword == keywordAdditionalProperties {
			deferred = append(deferred, violation)

			continue
		}

		primary = append(primary, violation)
	}

	return primary, deferred
}

func collectViolations(node *jsonschema.ValidationError, instance any, parent schemaNode) []violation {
	causes := node.Causes

	switch node.ErrorKind.(type) {
	case *kind.OneOf:
		causes = oneOfBranch(node, instance)
	case *kind.PropertyNames:
		causes = nil
	}

	if len(causes) > 0 {
		current := schemaNode{location: node.InstanceLocation, schemaURL: resolvedSchemaURL(node)}

		collected := make([]violation, 0, len(causes))
		for _, cause := range causes {
			collected = append(collected, collectViolations(cause, instance, current)...)
		}

		return collected
	}

	return leafViolations(node, instance, parent)
}

func leafViolations(node *jsonschema.ValidationError, instance any, parent schemaNode) []violation {
	switch detail := node.ErrorKind.(type) {
	case *kind.PropertyNames:
		location := propertyNamesLocation(parent, node.SchemaURL)

		return []violation{{
			location: location,
			keyword:  keywordPropertyNames,
			detail:   detail,
			value:    valueAt(instance, location),
		}}
	case *kind.AdditionalProperties:
		return []violation{{
			location: node.InstanceLocation,
			keyword:  keywordAdditionalProperties,
			detail:   detail,
		}}
	case *kind.Required:
		missing := make([]violation, 0, len(detail.Missing))
		for _, property := range detail.Missing {
			missing = append(missing, violation{
				location: append(slices.Clone(node.InstanceLocation), property),
				keyword:  keywordRequired,
				detail:   detail,
			})
		}

		return missing
	default:
		return []violation{{
			location:  node.InstanceLocation,
			schemaURL: node.SchemaURL,
			keyword:   keywordOf(node.ErrorKind),
			detail:    node.ErrorKind,
			value:     valueAt(instance, node.InstanceLocation),
		}}
	}
}

func propertyNamesLocation(parent schemaNode, schemaURL string) []string {
	suffix, found := strings.CutPrefix(schemaURL, parent.schemaURL)
	if !found {
		return parent.location
	}

	location := slices.Clone(parent.location)

	tokens := strings.Split(strings.TrimPrefix(suffix, "/"), "/")
	for index, token := range tokens {
		if token == "properties" && index+1 < len(tokens) {
			location = append(location, tokens[index+1])
		}
	}

	return location
}

func resolvedSchemaURL(node *jsonschema.ValidationError) string {
	reference, isReference := node.ErrorKind.(*kind.Reference)
	if isReference {
		return reference.URL
	}

	return node.SchemaURL
}

func oneOfBranch(node *jsonschema.ValidationError, instance any) []*jsonschema.ValidationError {
	const firstBranch, secondBranch = 0, 1

	value := valueAt(instance, node.InstanceLocation)

	if isVersionFileEntry(node.InstanceLocation) {
		if _, isScalar := value.(string); isScalar {
			return branchAt(node, firstBranch)
		}

		return branchAt(node, secondBranch)
	}

	object, _ := value.(map[string]any)

	targetType, _ := object["type"].(string)
	if targetType == string(TargetTypeDerived) {
		return branchAt(node, secondBranch)
	}

	return branchAt(node, firstBranch)
}

func isVersionFileEntry(location []string) bool {
	const entryDepth = 2

	return len(location) >= entryDepth && location[len(location)-entryDepth] == "version_files"
}

func branchAt(node *jsonschema.ValidationError, index int) []*jsonschema.ValidationError {
	if index >= len(node.Causes) {
		return node.Causes
	}

	return []*jsonschema.ValidationError{node.Causes[index]}
}

func valueAt(instance any, location []string) any {
	current := instance

	for _, segment := range location {
		switch typed := current.(type) {
		case map[string]any:
			value, exists := typed[segment]
			if !exists {
				return nil
			}

			current = value
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(typed) {
				return nil
			}

			current = typed[index]
		default:
			return nil
		}
	}

	return current
}

func describeViolations(violations []violation, doc *yaml.Node, schemaDoc map[string]any) string {
	slices.SortStableFunc(violations, func(left, right violation) int {
		return slices.Compare(left.location, right.location)
	})

	for _, rule := range schemaRules {
		for _, found := range violations {
			if rule.matches(found) {
				return rule.message(found)
			}
		}
	}

	if violations[0].keyword == keywordAdditionalProperties {
		return additionalPropertiesMessage(violations[0])
	}

	if invalidValue, isInvalidValue := violations[0].detail.(*kind.InvalidJsonValue); isInvalidValue {
		rawMap, isNonStringMap := invalidValue.Value.(map[any]any)
		if isNonStringMap && schemaLocationAllowsObject(schemaDoc, violations[0].schemaURL) {
			return nonStringMapKeysMessage(violations[0].location, rawMap, doc)
		}
	}

	return fallbackMessage(violations[0])
}

func schemaLocationAllowsObject(schemaDoc map[string]any, schemaURL string) bool {
	subschema := resolveSchemaPointer(schemaDoc, schemaFragment(schemaURL))
	if subschema == nil {
		return false
	}

	return schemaNodeAllowsObject(schemaDoc, subschema, make(map[string]struct{}))
}

func schemaFragment(rawURL string) string {
	_, fragment, hasFragment := strings.Cut(rawURL, "#")
	if !hasFragment {
		return ""
	}

	return fragment
}

func resolveSchemaPointer(root map[string]any, pointer string) map[string]any {
	if root == nil {
		return nil
	}

	if pointer == "" || pointer == "/" {
		return root
	}

	var current any = root

	for token := range strings.SplitSeq(strings.TrimPrefix(pointer, "/"), "/") {
		decoded := decodeJSONPointerToken(token)

		switch typed := current.(type) {
		case map[string]any:
			next, exists := typed[decoded]
			if !exists {
				return nil
			}

			current = next
		case []any:
			index, err := strconv.Atoi(decoded)
			if err != nil || index < 0 || index >= len(typed) {
				return nil
			}

			current = typed[index]
		default:
			return nil
		}
	}

	result, _ := current.(map[string]any)

	return result
}

func decodeJSONPointerToken(token string) string {
	unescaped, err := url.PathUnescape(token)
	if err == nil {
		token = unescaped
	}

	token = strings.ReplaceAll(token, "~1", "/")

	return strings.ReplaceAll(token, "~0", "~")
}

func schemaNodeAllowsObject(
	schemaDoc map[string]any,
	node map[string]any,
	visited map[string]struct{},
) bool {
	if node == nil {
		return false
	}

	if ref, ok := node["$ref"].(string); ok {
		if fragment, isLocal := strings.CutPrefix(ref, "#"); isLocal {
			if _, seen := visited[fragment]; seen {
				return false
			}

			visited[fragment] = struct{}{}

			return schemaNodeAllowsObject(schemaDoc, resolveSchemaPointer(schemaDoc, fragment), visited)
		}
	}

	if schemaTypeAllowsObject(node["type"]) {
		return true
	}

	for _, keyword := range []string{"oneOf", "anyOf"} {
		branches, ok := node[keyword].([]any)
		if !ok {
			continue
		}

		for _, rawBranch := range branches {
			branch, isMap := rawBranch.(map[string]any)
			if isMap && schemaNodeAllowsObject(schemaDoc, branch, visited) {
				return true
			}
		}
	}

	return false
}

func schemaTypeAllowsObject(rawType any) bool {
	switch typed := rawType.(type) {
	case string:
		return typed == "object"
	case []any:
		return slices.Contains(typed, any("object"))
	default:
		return false
	}
}
