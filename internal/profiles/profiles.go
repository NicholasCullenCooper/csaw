package profiles

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

type Profile struct {
	Name                string
	Description         string
	Include             []string
	Exclude             []string
	IncludeIgnored      bool
	IncludeExperimental bool
}

type Resolver interface {
	Resolve(name string) (Profile, error)
	All() (map[string]Profile, error)
}

// reservedKeys are top-level csaw.yml keys that are not profiles: "csaw"
// holds source policy, and "vendors" holds csaw vendor declarations.
var reservedKeys = []string{"csaw", "vendors"}

// dropReservedKeys removes the non-profile keys from a parsed csaw.yml.
func dropReservedKeys(raw map[string]any) {
	for _, key := range reservedKeys {
		delete(raw, key)
	}
}

// SourcePolicy holds source-level policy from the reserved "csaw" key in csaw.yml.
type SourcePolicy struct {
	Protected []string
}

type FileResolver struct {
	file        string
	definitions map[string]definition
	policy      SourcePolicy
	warnings    []string
}

// profileFields are the fields a profile may have, and sourcePolicyKeys
// the keys of the reserved "csaw" block.
var (
	profileFields    = []string{"description", "exclude", "extends", "include", "includeExperimental", "includeIgnored"}
	sourcePolicyKeys = []string{"protected"}
)

type definition struct {
	Description         string
	Extends             []string
	Include             []string
	Exclude             []string
	IncludeIgnored      bool
	IncludeExperimental bool
	// Unknown holds the fields the file gave that csaw does not read.
	Unknown []string
}

func NewFileResolver(file string) (*FileResolver, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	var raw map[string]any
	if err := yaml.Unmarshal([]byte(runtime.StripBOM(string(content))), &raw); err != nil {
		return nil, err
	}

	// Extract source-level policy from reserved "csaw" key
	var policy SourcePolicy
	var warnings []string
	if csawBlock, ok := raw["csaw"]; ok {
		var unknown []string
		var err error
		policy, unknown, err = extractSourcePolicy(csawBlock)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, unknownPolicyKeyWarnings("csaw.yml", unknown)...)
	}
	dropReservedKeys(raw)

	definitions := make(map[string]definition, len(raw))
	for _, name := range sortedKeys(raw) {
		definition, err := normalizeDefinition(name, raw[name])
		if err != nil {
			return nil, err
		}
		definitions[name] = definition
		warnings = append(warnings, unknownFieldWarnings("csaw.yml", name, definition.Unknown)...)
	}
	warnings = append(warnings, misplacedPolicyKeyWarnings("csaw.yml", sortedKeys(raw))...)

	return &FileResolver{file: file, definitions: definitions, policy: policy, warnings: warnings}, nil
}

// Warnings lists what the file says that csaw does not read. Such a field
// is ignored, which is right for one a later csaw added and wrong for one
// that is misspelled, so the author is told.
func (r *FileResolver) Warnings() []string {
	return append([]string(nil), r.warnings...)
}

func sortedKeys(raw map[string]any) []string {
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func unknownFieldWarnings(where string, profile string, unknown []string) []string {
	warnings := make([]string, 0, len(unknown))
	for _, field := range unknown {
		warnings = append(warnings, fmt.Sprintf("profile %s in %s has a field csaw does not read, %q, and ignores it. A profile's fields are %s", profile, where, field, strings.Join(profileFields, ", ")))
	}
	return warnings
}

// misplacedPolicyKeyWarnings speaks up when a key of the csaw block is
// written at the top of the file, where it is a profile of that name. For
// protected that is a list of files someone meant to protect, and nothing
// protected.
func misplacedPolicyKeyWarnings(where string, profileNames []string) []string {
	var warnings []string
	for _, name := range profileNames {
		for _, key := range sourcePolicyKeys {
			if name == key {
				warnings = append(warnings, fmt.Sprintf("%s has %q at the top of the file, where it is a profile of that name and protects nothing. To protect files, put it under the csaw key: a line csaw:, then %s: and its paths indented below it", where, key, key))
			}
		}
	}
	return warnings
}

func unknownPolicyKeyWarnings(where string, unknown []string) []string {
	warnings := make([]string, 0, len(unknown))
	for _, key := range unknown {
		warnings = append(warnings, fmt.Sprintf("the csaw block in %s has a key csaw does not read, %q, and ignores it. Its keys are %s", where, key, strings.Join(sourcePolicyKeys, ", ")))
	}
	return warnings
}

// Policy returns the source-level policy (protected files, etc.).
func (r *FileResolver) Policy() SourcePolicy {
	return r.policy
}

// extractSourcePolicy parses the "csaw" block in csaw.yml. It returns the
// keys it does not know.
//
// The block says which files other sources may not override. Read
// loosely, a mistake in it would switch that off without a word, so a
// block or a list of the wrong shape is an error and not an empty policy.
func extractSourcePolicy(value any) (SourcePolicy, []string, error) {
	policy := SourcePolicy{}
	if value == nil {
		return policy, nil, nil
	}
	block, ok := toStringMap(value)
	if !ok {
		return policy, nil, errors.New("the csaw block in csaw.yml must be a mapping, such as `csaw: {protected: [AGENTS.md]}`")
	}
	var unknown []string
	for _, key := range sortedKeys(block) {
		if key != "protected" {
			unknown = append(unknown, key)
		}
	}
	switch protected := block["protected"].(type) {
	case nil:
	case string:
		policy.Protected = []string{protected}
	case []any:
		for _, item := range protected {
			path, ok := item.(string)
			if !ok {
				return SourcePolicy{}, nil, fmt.Errorf("csaw.protected in csaw.yml must be a list of paths; %v is not one", item)
			}
			policy.Protected = append(policy.Protected, path)
		}
	default:
		return SourcePolicy{}, nil, errors.New("csaw.protected in csaw.yml must be a list of paths")
	}
	return policy, unknown, nil
}

// toStringMap normalizes either map[string]any or map[any]any to map[string]any.
func toStringMap(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	case map[any]any:
		result := make(map[string]any, len(typed))
		for k, v := range typed {
			if key, ok := k.(string); ok {
				result[key] = v
			}
		}
		return result, true
	}
	return nil, false
}

func (r *FileResolver) Resolve(name string) (Profile, error) {
	resolved, _, err := r.resolve(name, map[string]bool{})
	return resolved, err
}

func (r *FileResolver) All() (map[string]Profile, error) {
	result := make(map[string]Profile, len(r.definitions))
	for name := range r.definitions {
		profile, err := r.Resolve(name)
		if err != nil {
			return nil, err
		}
		result[name] = profile
	}
	return result, nil
}

func (r *FileResolver) resolve(name string, stack map[string]bool) (Profile, map[string]Profile, error) {
	if stack[name] {
		return Profile{}, nil, fmt.Errorf("profile cycle detected while resolving %q", name)
	}

	definition, ok := r.definitions[name]
	if !ok {
		return Profile{}, nil, fmt.Errorf("unknown profile %q", name)
	}

	stack[name] = true
	defer delete(stack, name)

	profile := Profile{
		Name:        name,
		Description: definition.Description,
	}

	for _, parentName := range definition.Extends {
		parent, _, err := r.resolve(parentName, stack)
		if err != nil {
			return Profile{}, nil, err
		}
		profile.Include = mergeUnique(profile.Include, parent.Include)
		profile.Exclude = mergeUnique(profile.Exclude, parent.Exclude)
		profile.IncludeIgnored = profile.IncludeIgnored || parent.IncludeIgnored
		profile.IncludeExperimental = profile.IncludeExperimental || parent.IncludeExperimental
	}

	profile.Include = mergeUnique(profile.Include, definition.Include)
	profile.Exclude = mergeUnique(profile.Exclude, definition.Exclude)
	profile.IncludeIgnored = profile.IncludeIgnored || definition.IncludeIgnored
	profile.IncludeExperimental = profile.IncludeExperimental || definition.IncludeExperimental

	return profile, nil, nil
}

func normalizeDefinition(name string, value any) (definition, error) {
	switch typed := value.(type) {
	case []any:
		include, err := toStringSlice(typed)
		if err != nil {
			return definition{}, fmt.Errorf("profile %q: %w", name, err)
		}
		return definition{Include: include}, nil
	case map[string]any:
		return normalizeMapDefinition(name, typed)
	case map[any]any:
		converted := make(map[string]any, len(typed))
		for key, item := range typed {
			stringKey, ok := key.(string)
			if !ok {
				return definition{}, fmt.Errorf("profile %q has a non-string field name", name)
			}
			converted[stringKey] = item
		}
		return normalizeMapDefinition(name, converted)
	default:
		return definition{}, fmt.Errorf("profile %q must be a list or object", name)
	}
}

func normalizeMapDefinition(name string, value map[string]any) (definition, error) {
	var result definition

	if description, ok := value["description"]; ok {
		text, ok := description.(string)
		if !ok {
			return definition{}, fmt.Errorf("profile %q has an invalid description", name)
		}
		result.Description = text
	}

	if includeIgnored, ok := value["includeIgnored"]; ok {
		flag, ok := includeIgnored.(bool)
		if !ok {
			return definition{}, fmt.Errorf("profile %q has an invalid includeIgnored", name)
		}
		result.IncludeIgnored = flag
	}

	if includeExperimental, ok := value["includeExperimental"]; ok {
		flag, ok := includeExperimental.(bool)
		if !ok {
			return definition{}, fmt.Errorf("profile %q has an invalid includeExperimental", name)
		}
		result.IncludeExperimental = flag
	}

	if rawExtends, ok := value["extends"]; ok {
		extends, err := normalizeExtends(rawExtends)
		if err != nil {
			return definition{}, fmt.Errorf("profile %q: %w", name, err)
		}
		result.Extends = extends
	}

	if rawInclude, ok := value["include"]; ok {
		include, err := normalizeStringSlice(rawInclude)
		if err != nil {
			return definition{}, fmt.Errorf("profile %q: %w", name, err)
		}
		result.Include = include
	}

	if rawExclude, ok := value["exclude"]; ok {
		exclude, err := normalizeStringSlice(rawExclude)
		if err != nil {
			return definition{}, fmt.Errorf("profile %q: %w", name, err)
		}
		result.Exclude = exclude
	}

	for _, key := range sortedKeys(value) {
		known := false
		for _, field := range profileFields {
			if key == field {
				known = true
			}
		}
		if !known {
			result.Unknown = append(result.Unknown, key)
		}
	}

	if len(result.Include) == 0 && len(result.Extends) == 0 {
		return definition{}, fmt.Errorf("profile %q must define include or extends", name)
	}

	return result, nil
}

func normalizeExtends(value any) ([]string, error) {
	switch typed := value.(type) {
	case string:
		return []string{typed}, nil
	default:
		return normalizeStringSlice(value)
	}
}

func normalizeStringSlice(value any) ([]string, error) {
	switch typed := value.(type) {
	case []any:
		return toStringSlice(typed)
	case []string:
		return typed, nil
	default:
		return nil, errors.New("expected a string or list of strings")
	}
}

func toStringSlice(values []any) ([]string, error) {
	result := make([]string, 0, len(values))
	for _, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("expected a list of strings")
		}
		result = append(result, text)
	}
	return result, nil
}

func mergeUnique(current []string, additions []string) []string {
	seen := make(map[string]struct{}, len(current))
	for _, item := range current {
		seen[item] = struct{}{}
	}

	for _, item := range additions {
		if _, ok := seen[item]; ok {
			continue
		}
		current = append(current, item)
		seen[item] = struct{}{}
	}

	return current
}

func SortedNames(values map[string]Profile) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func JoinPatterns(values []string) string {
	return strings.Join(values, ", ")
}
