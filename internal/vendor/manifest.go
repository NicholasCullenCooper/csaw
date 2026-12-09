package vendor

import (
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

// ManifestFileName is the source-registry config file that declares vendors
// (alongside profiles). Same file csaw uses for profile config; vendors
// live under a top-level `vendors:` key.
const ManifestFileName = "csaw.yml"

// ValidName checks a vendor name. The name becomes a directory under the
// source's vendor/ folder, which csaw empties and refills on every sync,
// and a log file name in csaw's cache, so it must be one plain name: no
// path separator, not "." or "..", no leading dot or dash.
func ValidName(name string) error {
	if err := sources.ValidName(name); err != nil || strings.HasPrefix(name, ".") {
		return fmt.Errorf("invalid vendor name %q: use a plain name such as \"community\"", name)
	}
	return nil
}

// Validate checks a declaration before csaw acts on it. A source's csaw.yml
// is written by whoever can push to that source, and its vendors block
// names what csaw clones and where it puts the result: the name is a
// directory, and the URL and ref are handed to git, which would read one
// that begins with a dash as an option.
func (d Declaration) Validate() error {
	if err := ValidName(d.Name); err != nil {
		return err
	}
	if err := sources.ValidCloneURL(d.URL); err != nil {
		return fmt.Errorf("vendor %q: %w", d.Name, err)
	}
	// csaw.yml and vendor.lock.yaml are committed with the source, and
	// the URL goes into both. The message does not repeat it.
	if sources.URLHasPassword(d.URL) {
		return fmt.Errorf("vendor %q: its URL holds a password, and csaw.yml is committed with the source. Take it out of the URL and let git supply it", d.Name)
	}
	if d.Ref != "" {
		if err := sources.ValidRef(d.Ref); err != nil {
			return fmt.Errorf("vendor %q: %w", d.Name, err)
		}
	}
	return nil
}

// Dir returns the directory a vendor's files are kept in, refusing a name
// that is not a plain name and a vendor/ folder that is a link out of the
// source.
func Dir(registryRoot string, name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	return workspace.SourcePath(registryRoot, "vendor/"+name)
}

// existingDir is Dir for a folder csaw is about to read from. A link
// committed at vendor/<name> would make every path under it a path
// somewhere else; sync replaces such a link, but nothing reads through it.
func existingDir(registryRoot string, name string) (string, error) {
	dir, err := Dir(registryRoot, name)
	if err != nil {
		return "", err
	}
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return "", fmt.Errorf("vendor/%s is not a folder csaw made (it is a link or a file). Remove it and run csaw vendor sync", name)
	}
	return dir, nil
}

// LoadDeclarations reads the `vendors:` block from the registry's csaw.yml.
// Returns nil + nil error if the file exists but has no vendors block, or
// if csaw.yml doesn't exist.
//
// Each declaration's URL is normalized through the shorthand parser
// (gh:/gl:/bb: prefixes resolved to canonical git URLs); the parser also
// extracts any `#ref` from shorthand and writes it to the Ref field if
// not explicitly set.
func LoadDeclarations(registryRoot string) ([]Declaration, error) {
	path := filepath.Join(registryRoot, ManifestFileName)
	data, err := workspace.ReadFileInside(registryRoot, path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var raw struct {
		Vendors map[string]Declaration `yaml:"vendors"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse vendors block from %s: %w", path, err)
	}

	if len(raw.Vendors) == 0 {
		return nil, nil
	}

	out := make([]Declaration, 0, len(raw.Vendors))
	for name, d := range raw.Vendors {
		d.Name = name
		if d.URL == "" {
			return nil, fmt.Errorf("vendor %q in %s: missing required url", name, path)
		}
		// Normalize shorthand to canonical URL + extract ref if embedded.
		if sources.IsShorthand(d.URL) {
			parsed, err := sources.ParseShorthand(d.URL)
			if err != nil {
				return nil, fmt.Errorf("vendor %q in %s: %w", name, path, err)
			}
			d.URL = parsed.URL
			if d.Ref == "" {
				d.Ref = parsed.Ref
			}
		}
		if err := d.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, d)
	}
	// A map has no order, and the order here is the order vendors are
	// synced and listed in.
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// AddDeclaration appends a vendor entry to csaw.yml at the registry root,
// creating the `vendors:` block if absent. Refuses to overwrite an
// existing vendor with the same name — caller should `csaw vendor remove`
// then `csaw vendor add` to replace.
//
// Preserves existing csaw.yml content via a two-step edit: parse → modify
// the vendors map → re-serialize. This loses comments in the file (a known
// limitation; the file is config, not narrative).
func AddDeclaration(registryRoot string, decl Declaration) error {
	if decl.Name == "" {
		return fmt.Errorf("vendor name is required")
	}
	if decl.URL == "" {
		return fmt.Errorf("vendor URL is required")
	}
	if err := decl.Validate(); err != nil {
		return err
	}

	path := filepath.Join(registryRoot, ManifestFileName)
	var content map[string]interface{}

	data, err := workspace.ReadFileInside(registryRoot, path)
	switch {
	case err == nil:
		if err := yaml.Unmarshal(data, &content); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	case os.IsNotExist(err):
		content = map[string]interface{}{}
	default:
		return fmt.Errorf("read %s: %w", path, err)
	}
	if content == nil {
		content = map[string]interface{}{}
	}

	vendorsRaw, _ := content["vendors"]
	var vendors map[string]interface{}
	switch v := vendorsRaw.(type) {
	case map[string]interface{}:
		vendors = v
	case map[interface{}]interface{}:
		// Older yaml.v3 idiom; normalize.
		vendors = map[string]interface{}{}
		for k, val := range v {
			if ks, ok := k.(string); ok {
				vendors[ks] = val
			}
		}
	default:
		vendors = map[string]interface{}{}
	}

	if _, exists := vendors[decl.Name]; exists {
		return fmt.Errorf("vendor %q already declared in %s; remove it first to replace", decl.Name, path)
	}

	entry := map[string]interface{}{"url": decl.URL}
	if decl.Ref != "" {
		entry["ref"] = decl.Ref
	}
	if len(decl.Include) > 0 {
		entry["include"] = decl.Include
	}
	if len(decl.Exclude) > 0 {
		entry["exclude"] = decl.Exclude
	}
	vendors[decl.Name] = entry
	content["vendors"] = vendors

	out, err := yaml.Marshal(content)
	if err != nil {
		return fmt.Errorf("marshal updated %s: %w", path, err)
	}
	if err := runtime.WriteFileAtomic(path, out, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// RemoveDeclaration deletes a vendor entry from csaw.yml. Returns an
// error if the vendor wasn't declared (silent removal would mask typos).
func RemoveDeclaration(registryRoot, name string) error {
	if name == "" {
		return fmt.Errorf("vendor name is required")
	}
	path := filepath.Join(registryRoot, ManifestFileName)
	data, err := workspace.ReadFileInside(registryRoot, path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	var content map[string]interface{}
	if err := yaml.Unmarshal(data, &content); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}

	vendorsRaw, ok := content["vendors"]
	if !ok {
		return fmt.Errorf("no vendors block in %s", path)
	}
	vendors, ok := vendorsRaw.(map[string]interface{})
	if !ok {
		if v, ok := vendorsRaw.(map[interface{}]interface{}); ok {
			vendors = map[string]interface{}{}
			for k, val := range v {
				if ks, ok := k.(string); ok {
					vendors[ks] = val
				}
			}
		} else {
			return fmt.Errorf("vendors block in %s has unexpected type", path)
		}
	}

	if _, exists := vendors[name]; !exists {
		return fmt.Errorf("vendor %q not declared in %s", name, path)
	}
	delete(vendors, name)

	if len(vendors) == 0 {
		delete(content, "vendors")
	} else {
		content["vendors"] = vendors
	}

	out, err := yaml.Marshal(content)
	if err != nil {
		return err
	}
	return runtime.WriteFileAtomic(path, out, 0o644)
}
