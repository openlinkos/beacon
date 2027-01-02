package configdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Files is a configuration as files, by their path in an import or export directory, with forward
// slashes: catalog/*.yaml (probe locations, resources, status pages and Docker hosts, which may be split
// over several files) and monitors/*.yaml (monitors, tags and alert rules, under the keys monitors, tags
// and alert_rules; of the alert rules only those stored: the built-in ones nobody changed are in no file). An
// import also reads the layout from before monitors, targets/*.yaml (target sets), targets/modules.yml
// (the module file) and heartbeats in the catalogue, and turns it into monitors (monitor.FromLegacy).
type Files map[string]string

// ModulesFile is the path of the module file of the layout from before monitors.
const ModulesFile = "targets/modules.yml"

// MonitorsFile is where an export writes the monitors and tags.
const MonitorsFile = "monitors/monitors.yaml"

// RulesFile is where an export writes the stored alert rules.
const RulesFile = "monitors/alert_rules.yaml"

var fileDirs = []string{"catalog", "monitors", "targets"}

// fileIn reports the directory (catalog, monitors or targets) and the name of a *.yaml file at path,
// or false.
func fileIn(path string) (dir, name string, ok bool) {
	dir, name, _ = strings.Cut(path, "/")
	if !slices.Contains(fileDirs, dir) || !strings.HasSuffix(name, ".yaml") || len(name) == len(".yaml") ||
		strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") || strings.ContainsFunc(name, unicode.IsControl) {
		return "", "", false
	}
	return dir, name, true
}

func badPath(p string) error {
	return fmt.Errorf("%w: %s: an import holds catalog/*.yaml and monitors/*.yaml (or, from before monitors, targets/*.yaml and %s)",
		ErrBadInput, p, ModulesFile)
}

// monitorFile is what a file in monitors/ holds.
type monitorFile struct {
	Monitors []monitor.Monitor `yaml:"monitors,omitempty"`
	Tags     []monitor.TagDef  `yaml:"tags,omitempty"`
	Rules    []rules.Rule      `yaml:"alert_rules,omitempty"`
}

// entries checks the files, turns what they hold from before monitors into monitors, and returns what
// the database holds.
func (f Files) entries() (map[string][]byte, error) {
	cat, tgt := map[string][]byte{}, map[string][]byte{}
	var mods *probe.Modules
	var mf monitorFile
	var errs []error
	for _, p := range sortedKeys(f) {
		if p == ModulesFile {
			ms, err := probe.ParseModules([]byte(f[p]))
			if err == nil {
				err = probe.CheckSecretFiles(ms)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", ModulesFile, err))
			}
			mods = ms
			continue
		}
		dir, name, ok := fileIn(p)
		switch {
		case !ok:
			return nil, badPath(p)
		case dir == "catalog":
			cat[name] = []byte(f[p])
		case dir == "targets":
			tgt[name] = []byte(f[p])
		default:
			var part monitorFile
			dec := yaml.NewDecoder(strings.NewReader(f[p]))
			dec.KnownFields(true)
			if err := dec.Decode(&part); err != nil && !errors.Is(err, io.EOF) {
				errs = append(errs, fmt.Errorf("%s: %w", p, err))
				continue
			}
			mf.Monitors = append(mf.Monitors, part.Monitors...)
			mf.Tags = append(mf.Tags, part.Tags...)
			mf.Rules = append(mf.Rules, part.Rules...)
		}
	}
	c, err := catalog.Parse(cat)
	if c == nil {
		return nil, fmt.Errorf("%w: catalogue: %w", ErrInvalid, err)
	}
	if err != nil {
		errs = append(errs, fmt.Errorf("catalogue: %w", err))
	}
	set, err := targets.Parse(tgt, locationIDs(c))
	if err != nil {
		errs = append(errs, fmt.Errorf("targets: %w", err))
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, errors.Join(errs...))
	}
	legacy := monitor.Legacy{Sets: map[string][]targets.Group{}, Modules: mods, Heartbeats: c.Heartbeats, Locations: locationIDs(c)}
	for _, file := range set.Files() {
		legacy.Sets[strings.TrimSuffix(file, ".yaml")] = set.Groups(file)
	}
	taken := map[string]bool{}
	for _, m := range mf.Monitors {
		taken[m.ID] = true
	}
	converted, renamed, _ := monitor.FromLegacy(legacy, taken)
	out := map[string][]byte{}
	put := func(key string, v any) {
		b, _ := json.Marshal(v)
		out[key] = b
	}
	for _, l := range c.Locations {
		put(entryKey(KindLocation, l.ID), l)
	}
	for _, r := range c.Resources {
		put(entryKey(KindResource, r.Name), r)
	}
	for _, h := range c.DockerHosts {
		put(entryKey(KindDocker, h.Name), h)
	}
	for _, p := range c.StatusPages {
		for i := range p.Components {
			var svcs []string
			for _, s := range p.Components[i].Services {
				if ids, ok := renamed[s]; ok {
					svcs = append(svcs, ids...)
				} else {
					svcs = append(svcs, s)
				}
			}
			p.Components[i].Services = svcs
		}
		put(entryKey(KindStatus, p.Name), p)
	}
	for _, m := range append(mf.Monitors, converted...) {
		m.Normalize()
		if _, dup := out[entryKey(KindMonitor, m.ID)]; dup {
			return nil, fmt.Errorf("%w: monitor %s is listed twice", ErrInvalid, m.ID)
		}
		put(entryKey(KindMonitor, m.ID), m)
	}
	for _, t := range mf.Tags {
		put(entryKey(KindTag, t.Name), t)
	}
	for _, r := range mf.Rules {
		r.Normalize()
		r.Builtin = ""
		if _, dup := out[entryKey(KindRule, r.ID)]; dup {
			return nil, fmt.Errorf("%w: alert rule %s is listed twice", ErrInvalid, r.ID)
		}
		if err := checkKey(KindRule, r.ID); err != nil {
			return nil, err
		}
		put(entryKey(KindRule, r.ID), r)
	}
	return out, nil
}

// Import makes the configuration the one in the files, as one change: what the files do not hold is
// removed. With dryRun it only works out the change.
func (s *Service) Import(ctx context.Context, who Actor, f Files, note string, dryRun bool) (store.ConfigChange, error) {
	next, err := f.entries()
	if err != nil {
		return store.ConfigChange{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commitChecked(ctx, who, "import", note, 0, next, dryRun, 0, nil)
}

// Export writes the configuration in force as files, in the layout Import reads, so that importing
// them changes nothing. Lists are in the order of their ids and names.
func (s *Service) Export() (Files, int64, error) {
	st := s.state.Load()
	f := Files{}
	write := func(path string, x any) error {
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(x); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := enc.Close(); err != nil {
			return err
		}
		f[path] = buf.String()
		return nil
	}
	var errs []error
	if locations := st.stored(); len(locations) > 0 {
		errs = append(errs, write("catalog/locations.yaml", catalog.Catalog{Locations: locations}))
	}
	if len(st.Catalog.Resources) > 0 {
		errs = append(errs, write("catalog/resources.yaml", catalog.Catalog{Resources: st.Catalog.Resources}))
	}
	if len(st.Catalog.StatusPages) > 0 {
		errs = append(errs, write("catalog/status_pages.yaml", catalog.Catalog{StatusPages: st.Catalog.StatusPages}))
	}
	if len(st.Catalog.DockerHosts) > 0 {
		errs = append(errs, write("catalog/docker_hosts.yaml", catalog.Catalog{DockerHosts: st.Catalog.DockerHosts}))
	}
	if len(st.Monitors) > 0 || len(st.Tags) > 0 {
		errs = append(errs, write(MonitorsFile, monitorFile{Monitors: st.Monitors, Tags: st.Tags}))
	}
	if len(st.storedRules) > 0 {
		errs = append(errs, write(RulesFile, monitorFile{Rules: st.storedRules}))
	}
	return f, st.Version, errors.Join(errs...)
}

// ReadDir reads an import directory: dir/catalog/*.yaml and dir/monitors/*.yaml, or from before
// monitors dir/targets/*.yaml and dir/targets/modules.yml.
func ReadDir(dir string) (Files, error) {
	if fi, err := os.Stat(dir); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	f := Files{}
	for _, sub := range fileDirs {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, sub, e.Name())) //nolint:gosec // inside the directory the operator names
			if err != nil {
				return nil, err
			}
			f[sub+"/"+e.Name()] = string(b)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(ModulesFile))) //nolint:gosec // the operator names the directory
	switch {
	case err == nil:
		f[ModulesFile] = string(b)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	if len(f) == 0 {
		return nil, fmt.Errorf("%s holds no configuration: an import directory has catalog/*.yaml and monitors/*.yaml", dir)
	}
	return f, nil
}

// WriteDir writes an export into dir, in the layout ReadDir reads, and removes the *.yaml files there
// (and a module file from before monitors) that the export does not hold, so that importing dir again
// gives the same configuration. It returns the paths written and removed.
func WriteDir(dir string, f Files) (written, removed []string, err error) {
	for p := range f {
		if _, _, ok := fileIn(p); !ok {
			return nil, nil, badPath(p)
		}
	}
	for _, sub := range fileDirs {
		d := filepath.Join(dir, sub)
		entries, err := os.ReadDir(d)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			p := sub + "/" + e.Name()
			_, _, isYAML := fileIn(p)
			if !e.Type().IsRegular() || (!isYAML && p != ModulesFile) {
				continue
			}
			if _, keep := f[p]; !keep {
				if err := os.Remove(filepath.Join(d, e.Name())); err != nil {
					return nil, nil, err
				}
				removed = append(removed, p)
			}
		}
	}
	for _, p := range sortedKeys(f) {
		path := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(path, []byte(f[p]), 0o640); err != nil { //nolint:gosec // the operator names the directory
			return nil, nil, err
		}
		written = append(written, p)
	}
	slices.Sort(removed)
	return written, removed, nil
}
