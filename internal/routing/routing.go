// Package routing loads and validates the routing map (.kb/routing.yaml) and
// matches changed source paths to knowledge pages.
package routing

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"go.yaml.in/yaml/v4"
)

// Version is the only routing map version this build reads.
const Version = 1

// DefaultPath is the routing map location inside a knowledge repo checkout.
const DefaultPath = ".kb/routing.yaml"

// Map is a routing map, version 1.
type Map struct {
	Version int      `yaml:"version"`
	Default *Default `yaml:"default"`
	Sources []Source `yaml:"sources"`
}

// Default is the entry of every source repo that has none in Sources. Its
// pages hold the placeholders {repo} and {owner}.
type Default struct {
	Bundle  string   `yaml:"bundle"`
	Exclude []string `yaml:"exclude"`
	Routes  []Route  `yaml:"routes"`
}

// Source binds one source repo to one bundle and lists its routes.
type Source struct {
	Repo    string   `yaml:"repo"`
	Bundle  string   `yaml:"bundle"`
	Exclude []string `yaml:"exclude"`
	Routes  []Route  `yaml:"routes"`
}

// Route maps source path globs to one knowledge page. A non-empty Type allows
// the page to be created when it does not exist.
type Route struct {
	Page  string   `yaml:"page"`
	Type  string   `yaml:"type"`
	Paths []string `yaml:"paths"`
}

// Load reads and validates the routing map at path.
func Load(file string) (*Map, error) {
	data, err := os.ReadFile(file) //nolint:gosec // the path is an operator-supplied flag
	if err != nil {
		return nil, fmt.Errorf("routing map: %w", err)
	}
	m, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("routing map %s: %w", file, err)
	}
	return m, nil
}

// Parse decodes and validates a routing map. The version is checked before
// strict decoding, so a future version reports the version, not its new keys.
func Parse(data []byte) (*Map, error) {
	var header struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &header); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if header.Version != Version {
		return nil, fmt.Errorf("unsupported version %d: the supported version is %d", header.Version, Version)
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var m Map
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty file")
		}
		return nil, fmt.Errorf("decode: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate checks every rule and returns all violations joined.
func (m *Map) Validate() error {
	var errs []error
	if m.Default != nil {
		errs = append(errs, m.Default.validate()...)
	}
	seen := map[string]bool{}
	for i, s := range m.Sources {
		where := fmt.Sprintf("sources[%d] (%s)", i, s.Repo)
		if !validRepo(s.Repo) {
			errs = append(errs, fmt.Errorf("%s: repo %q is not owner/name", where, s.Repo))
		}
		key := strings.ToLower(s.Repo)
		if seen[key] {
			errs = append(errs, fmt.Errorf("%s: duplicate source %s", where, s.Repo))
		}
		seen[key] = true
		errs = append(errs, validateEntry(where, "source "+s.Repo, s.Bundle, s.Exclude, s.Routes)...)
	}
	return errors.Join(errs...)
}

// validateEntry checks the rules a source entry and the default share. Errors
// start with where; name is what they call the entry a target belongs to.
func validateEntry(where, name, bundle string, exclude []string, routes []Route) []error {
	var errs []error
	bundleOK := validBundle(bundle)
	if !bundleOK {
		errs = append(errs, fmt.Errorf("%s: bundle %q is not a relative directory", where, bundle))
	}
	for _, g := range exclude {
		if !doublestar.ValidatePattern(g) {
			errs = append(errs, fmt.Errorf("%s: invalid exclude glob %q", where, g))
		}
	}
	types := map[string]string{}
	for j, r := range routes {
		rwhere := fmt.Sprintf("%s routes[%d]", where, j)
		if err := checkTarget(bundle, r.Page, bundleOK); err != nil {
			errs = append(errs, fmt.Errorf("%s: %s target %q: %w", rwhere, name, r.Page, err))
		}
		if r.Type != "" {
			if prev, ok := types[r.Page]; ok && prev != r.Type {
				errs = append(errs, fmt.Errorf("%s: page %q has conflicting types %q and %q", rwhere, r.Page, prev, r.Type))
			} else if !ok {
				types[r.Page] = r.Type
			}
		}
		if len(r.Paths) == 0 {
			errs = append(errs, fmt.Errorf("%s: no paths", rwhere))
		}
		for _, g := range r.Paths {
			if !doublestar.ValidatePattern(g) {
				errs = append(errs, fmt.Errorf("%s: invalid glob %q", rwhere, g))
			}
		}
	}
	return errs
}

// Placeholders of a default page.
const (
	repoPlaceholder  = "{repo}"
	ownerPlaceholder = "{owner}"
)

func (d *Default) validate() []error {
	errs := validateEntry("default", "default", d.Bundle, d.Exclude, d.Routes)
	if len(d.Routes) == 0 {
		errs = append(errs, errors.New("default: no routes"))
	}
	if strings.ContainsAny(d.Bundle, "{}") {
		errs = append(errs, fmt.Errorf("default: bundle %q contains a brace: placeholders work only in a page", d.Bundle))
	}
	known := strings.NewReplacer(repoPlaceholder, "", ownerPlaceholder, "")
	for i, r := range d.Routes {
		where := fmt.Sprintf("default routes[%d]", i)
		if !strings.Contains(r.Page, repoPlaceholder) {
			errs = append(errs, fmt.Errorf("%s: page %q does not contain %s: every repo would write to it", where, r.Page, repoPlaceholder))
		}
		if strings.ContainsAny(known.Replace(r.Page), "{}") {
			errs = append(errs, fmt.Errorf("%s: page %q has an unknown placeholder: the known ones are %s and %s", where, r.Page, repoPlaceholder, ownerPlaceholder))
		}
		if !wholeSegments(r.Page) {
			errs = append(errs, fmt.Errorf("%s: page %q has a placeholder next to other text: it must fill a whole path segment, or two repos could write to one page", where, r.Page))
		}
		if r.Type == "" {
			errs = append(errs, fmt.Errorf("%s: no type: the page would never be created", where))
		}
	}
	return errs
}

// wholeSegments reports whether every placeholder in page fills a whole path
// segment, leaving out the .md extension of the page.
func wholeSegments(page string) bool {
	for _, seg := range strings.Split(strings.TrimSuffix(page, ".md"), "/") {
		for _, p := range []string{repoPlaceholder, ownerPlaceholder} {
			if strings.Contains(seg, p) && seg != p {
				return false
			}
		}
	}
	return true
}

func validRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && owner != "" && name != "" && !strings.Contains(name, "/")
}

func validBundle(b string) bool {
	return b != "" && b != "." && !path.IsAbs(b) && path.Clean(b) == b && !hasDotDot(b)
}

func hasDotDot(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}

// checkTarget enforces that a page is a relative .md path inside the bundle.
func checkTarget(bundle, page string, bundleOK bool) error {
	switch {
	case page == "":
		return errors.New("empty page")
	case path.IsAbs(page):
		return errors.New("absolute path")
	case hasDotDot(page):
		return errors.New(`".." segment`)
	case path.Clean(page) != page:
		return errors.New("not a clean path")
	case path.Ext(page) != ".md":
		return errors.New("not a .md page")
	case bundleOK && !strings.HasPrefix(page, bundle+"/"):
		return fmt.Errorf("outside bundle %q", bundle)
	}
	return nil
}

// Source returns the entry for repo, compared case-insensitively as GitHub
// does, else the default filled in for repo, or nil when neither covers it.
func (m *Map) Source(repo string) *Source {
	for i := range m.Sources {
		if strings.EqualFold(m.Sources[i].Repo, repo) {
			return &m.Sources[i]
		}
	}
	if m.Default == nil {
		return nil
	}
	return m.Default.source(repo)
}

// source returns a new entry for repo with the placeholders filled in, or nil
// when one of its pages would not be a concept page inside the bundle.
func (d *Default) source(repo string) *Source {
	if !validRepo(repo) {
		return nil
	}
	owner, name, _ := strings.Cut(strings.ToLower(repo), "/")
	fill := strings.NewReplacer(repoPlaceholder, name, ownerPlaceholder, owner)
	s := &Source{Repo: repo, Bundle: d.Bundle, Exclude: slices.Clone(d.Exclude)}
	for _, r := range d.Routes {
		page := fill.Replace(r.Page)
		if checkTarget(d.Bundle, page, true) != nil || !conceptPage(page) {
			return nil
		}
		s.Routes = append(s.Routes, Route{Page: page, Type: r.Type, Paths: slices.Clone(r.Paths)})
	}
	return s
}

// conceptPage reports whether page can hold a concept: it has no reserved OKF
// filename and is not in a .kb directory.
func conceptPage(page string) bool {
	base := path.Base(page)
	return base != "index.md" && base != "log.md" && !slices.Contains(strings.Split(page, "/"), ".kb")
}

// PageMatch is one planned page and the changed paths that routed to it.
type PageMatch struct {
	Page        string
	Type        string
	SourcePaths []string
}

// Result is the outcome of matching changed paths. Every list is sorted.
type Result struct {
	Pages    []PageMatch
	Unrouted []string
	Excluded []string
}

// Match routes changed paths. Exclude globs are evaluated first; a path that
// matches several routes is routed to every matched page.
func (s *Source) Match(paths []string) Result {
	pages := map[string]*PageMatch{}
	res := Result{Pages: []PageMatch{}, Unrouted: []string{}, Excluded: []string{}}
	for _, p := range sortedUnique(paths) {
		if anyMatch(s.Exclude, p) {
			res.Excluded = append(res.Excluded, p)
			continue
		}
		routed := false
		for _, r := range s.Routes {
			if !anyMatch(r.Paths, p) {
				continue
			}
			routed = true
			pm := pages[r.Page]
			if pm == nil {
				pm = &PageMatch{Page: r.Page}
				pages[r.Page] = pm
			}
			if pm.Type == "" {
				pm.Type = r.Type
			}
			if !slices.Contains(pm.SourcePaths, p) {
				pm.SourcePaths = append(pm.SourcePaths, p)
			}
		}
		if !routed {
			res.Unrouted = append(res.Unrouted, p)
		}
	}
	for _, pm := range pages {
		res.Pages = append(res.Pages, *pm)
	}
	slices.SortFunc(res.Pages, func(a, b PageMatch) int { return strings.Compare(a.Page, b.Page) })
	return res
}

func anyMatch(globs []string, p string) bool {
	for _, g := range globs {
		if ok, _ := doublestar.Match(g, p); ok {
			return true
		}
	}
	return false
}

func sortedUnique(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}
