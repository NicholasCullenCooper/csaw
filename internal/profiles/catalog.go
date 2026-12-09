package profiles

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type CatalogResolver struct {
	definitions map[string]definition
	policies    map[string]SourcePolicy // source name → policy
	warnings    []string
}

func NewCatalogResolver(paths runtime.Paths, catalog []sources.CatalogSource) (*CatalogResolver, error) {
	definitions := map[string]definition{}
	policies := map[string]SourcePolicy{}

	// The file in csaw's own home is the user's and may be a link into a
	// dotfiles repository. A source's is written by whoever can push to
	// the source, and is read only if it is a file of that source.
	var warnings []string
	if err := loadDefinitionsInto(definitions, policies, &warnings, filepath.Join(paths.Root, runtime.ProfilesFile), "", os.ReadFile); err != nil {
		return nil, err
	}
	for _, source := range catalog {
		root := source.Root
		inSource := func(file string) ([]byte, error) { return workspace.ReadFileInside(root, file) }
		if err := loadDefinitionsInto(definitions, policies, &warnings, filepath.Join(root, runtime.ProfilesFile), source.Name, inSource); err != nil {
			return nil, fmt.Errorf("source %s: %w", source.Name, err)
		}
	}

	return &CatalogResolver{definitions: definitions, policies: policies, warnings: warnings}, nil
}

// Warnings lists what the sources' csaw.yml files say that csaw does not
// read: a profile field or a key of the csaw block that is not one of
// csaw's. Each is ignored. That is right for one a later csaw added and
// wrong for one that is misspelled, so whoever mounts is told.
func (r *CatalogResolver) Warnings() []string {
	return append([]string(nil), r.warnings...)
}

// Policies returns the source-level policies by source name.
func (r *CatalogResolver) Policies() map[string]SourcePolicy {
	return r.policies
}

// ProtectedPaths returns a map of qualified paths (source/path) that are protected.
func (r *CatalogResolver) ProtectedPaths() map[string]bool {
	protected := make(map[string]bool)
	for sourceName, policy := range r.policies {
		for _, path := range policy.Protected {
			qualified := sourceName + "/" + runtime.NormalizeRegistryPath(path)
			protected[qualified] = true
		}
	}
	return protected
}

func (r *CatalogResolver) Resolve(name string) (Profile, error) {
	resolved, err := resolveDefinition(name, r.definitions, nil)
	if err == nil {
		return resolved, nil
	}
	// The name itself is not a profile, as opposed to one it extends: say
	// what is on offer, after the short form below has had its chance.
	if _, known := r.definitions[name]; !known {
		err = r.unknownProfile(name)
	}

	if !strings.Contains(name, "/") {
		var matches []string
		suffix := "/" + name
		for candidate := range r.definitions {
			if strings.HasSuffix(candidate, suffix) {
				matches = append(matches, candidate)
			}
		}
		if len(matches) == 1 {
			return resolveDefinition(matches[0], r.definitions, nil)
		}
	}

	return Profile{}, err
}

// unknownProfile is the error for a profile name nothing defines. It says
// what the user can ask for instead, because the usual causes are a source
// that is not registered yet and a mistyped name.
func (r *CatalogResolver) unknownProfile(name string) error {
	if len(r.definitions) == 0 {
		return fmt.Errorf("unknown profile %s: no source on this machine defines a profile. Register one with csaw source add <name> <path-or-url>", name)
	}
	names := make([]string, 0, len(r.definitions))
	for candidate := range r.definitions {
		names = append(names, candidate)
	}
	sort.Strings(names)

	if source, _, qualified := strings.Cut(name, "/"); qualified {
		var inSource []string
		for _, candidate := range names {
			if strings.HasPrefix(candidate, source+"/") {
				inSource = append(inSource, candidate)
			}
		}
		if len(inSource) > 0 {
			return fmt.Errorf("unknown profile %s. Source %s has: %s", name, source, listSome(inSource))
		}
		return fmt.Errorf("unknown profile %s: no registered source named %s defines a profile. Profiles here: %s", name, source, listSome(names))
	}
	return fmt.Errorf("unknown profile %s. Profiles here: %s", name, listSome(names))
}

// listSome joins up to eight names and says how many it left out.
func listSome(names []string) string {
	const most = 8
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s, and %d more (csaw profile list shows them all)", strings.Join(names[:most], ", "), len(names)-most)
}

// All returns every profile that resolves. One that does not, because it
// extends a profile that is not there or extends itself, is left out and
// reported by Broken: a mistake in one profile of one source must not hide
// every other profile from a command that lists them.
func (r *CatalogResolver) All() (map[string]Profile, error) {
	results := make(map[string]Profile, len(r.definitions))
	for name := range r.definitions {
		profile, err := resolveDefinition(name, r.definitions, nil)
		if err != nil {
			continue
		}
		results[name] = profile
	}
	return results, nil
}

// Broken returns, for each defined profile that cannot be resolved, why.
func (r *CatalogResolver) Broken() map[string]error {
	broken := make(map[string]error)
	for name := range r.definitions {
		if _, err := resolveDefinition(name, r.definitions, nil); err != nil {
			broken[name] = err
		}
	}
	return broken
}

func loadDefinitionsInto(target map[string]definition, policies map[string]SourcePolicy, warnings *[]string, file string, namespace string, read func(string) ([]byte, error)) error {
	content, err := read(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	var raw map[string]any
	if err := yaml.Unmarshal([]byte(runtime.StripBOM(string(content))), &raw); err != nil {
		return err
	}

	// Extract source-level policy from reserved "csaw" key
	where := "csaw.yml"
	if namespace != "" {
		where = "source " + namespace + "'s csaw.yml"
	}
	if csawBlock, ok := raw["csaw"]; ok {
		policy, unknown, err := extractSourcePolicy(csawBlock)
		if err != nil {
			return err
		}
		if policies != nil {
			policies[namespace] = policy
		}
		if warnings != nil {
			*warnings = append(*warnings, unknownPolicyKeyWarnings(where, unknown)...)
		}
	}
	dropReservedKeys(raw)
	if warnings != nil {
		*warnings = append(*warnings, misplacedPolicyKeyWarnings(where, sortedKeys(raw))...)
	}

	for _, name := range sortedKeys(raw) {
		definition, err := normalizeDefinition(name, raw[name])
		if err != nil {
			return err
		}
		if warnings != nil {
			*warnings = append(*warnings, unknownFieldWarnings(where, name, definition.Unknown)...)
		}

		key := qualifyProfileName(namespace, name)
		target[key] = qualifyDefinition(namespace, definition)
	}

	return nil
}

func qualifyProfileName(namespace string, name string) string {
	if namespace == "" || strings.Contains(name, "/") {
		return name
	}
	return namespace + "/" + name
}

func qualifyDefinition(namespace string, definition definition) definition {
	if namespace == "" {
		return definition
	}

	qualified := definition
	for index, parent := range definition.Extends {
		qualified.Extends[index] = qualifyProfileName(namespace, parent)
	}
	for index, pattern := range definition.Include {
		qualified.Include[index] = namespace + "/" + runtime.NormalizeRegistryPath(pattern)
	}
	for index, pattern := range definition.Exclude {
		qualified.Exclude[index] = namespace + "/" + runtime.NormalizeRegistryPath(pattern)
	}

	return qualified
}

// resolveDefinition resolves name and everything it extends. chain is the
// profiles being resolved on the way to name, outermost first, so an error
// can say which profile holds the mistake: the one a person asked for is
// often not the one that is wrong.
func resolveDefinition(name string, definitions map[string]definition, chain []string) (Profile, error) {
	for index, seen := range chain {
		if seen == name {
			return Profile{}, fmt.Errorf("profile cycle: %s extends %s", strings.Join(chain[index:], " extends "), name)
		}
	}

	definition, ok := definitions[name]
	if !ok {
		if len(chain) == 0 {
			return Profile{}, errors.New("unknown profile " + name)
		}
		return Profile{}, missingParent(chain[len(chain)-1], name, definitions)
	}

	// A copy, so that two parents of one profile do not see each other.
	chain = append(chain[:len(chain):len(chain)], name)

	profile := Profile{
		Name:        name,
		Description: definition.Description,
	}

	for _, parentName := range definition.Extends {
		parent, err := resolveDefinition(parentName, definitions, chain)
		if err != nil {
			return Profile{}, err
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

	return profile, nil
}

// missingParent is the error for a profile whose extends names a profile
// nothing defines. It names the profile that holds the line, and what the
// parent's source does define, since the usual cause is a misspelling.
func missingParent(child string, parent string, definitions map[string]definition) error {
	message := fmt.Sprintf("profile %s extends %s, and there is no profile of that name", child, parent)
	source, _, qualified := strings.Cut(parent, "/")
	if !qualified {
		return errors.New(message)
	}
	var inSource []string
	for candidate := range definitions {
		if strings.HasPrefix(candidate, source+"/") && candidate != child {
			inSource = append(inSource, candidate)
		}
	}
	if len(inSource) == 0 {
		return fmt.Errorf("%s: no registered source named %s defines another profile", message, source)
	}
	sort.Strings(inSource)
	return fmt.Errorf("%s. Source %s has: %s", message, source, listSome(inSource))
}
