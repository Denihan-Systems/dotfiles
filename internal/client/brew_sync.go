package client

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Keys include the provider and full tap name. Dependencies never enter this set.
type packagesSet map[string]bool
type brewState struct{ Shared, Installed packagesSet }
type brewPlan struct {
	migrations []migration
	before     packagesSet
	next       *brewState
	actions    []string
	recheck    bool
}

func decodeSoftware(text string) (packagesSet, error) {
	var sw Software
	md, err := toml.Decode(text, &sw)
	if err != nil || len(md.Undecoded()) > 0 || len(md.Keys()) == 0 {
		return nil, errors.New("invalid or empty software manifest")
	}
	set := packagesSet{}
	for kind, names := range map[string][]string{"formula": sw.Formula, "cask": sw.Cask} {
		for _, name := range names {
			id := kind + " " + name
			if !packageName(name) || set[id] {
				return nil, fmt.Errorf("invalid or duplicate Homebrew entry %q", id)
			}
			set[id] = true
		}
	}
	return set, nil
}
func (set packagesSet) manifest() (string, error) {
	sw := Software{Formula: []string{}, Cask: []string{}}
	for _, id := range slices.Sorted(maps.Keys(set)) {
		kind, name, _ := strings.Cut(id, " ")
		if kind == "formula" {
			sw.Formula = append(sw.Formula, name)
		} else {
			sw.Cask = append(sw.Cask, name)
		}
	}
	var buf bytes.Buffer
	err := toml.NewEncoder(&buf).Encode(sw)
	return buf.String(), err
}
func inventory(home string) (packagesSet, error) {
	have := packagesSet{}
	for _, kind := range []string{"formula", "cask"} {
		args := []string{"list", "--" + kind, "--full-name"}
		if kind == "formula" {
			args = append(args, "--installed-on-request")
		}
		cmd := exec.Command("brew", args...)
		cmd.Dir = home
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("brew %s: %w", strings.Join(args, " "), err)
		}
		for _, n := range strings.Fields(string(out)) {
			if !packageName(n) {
				return nil, fmt.Errorf("unexpected brew name %q", n)
			}
			have[kind+" "+n] = true
		}
	}
	return have, nil
}
func (set packagesSet) change(id string, on bool) {
	if on {
		set[id] = true
	} else {
		delete(set, id)
	}
}
func changes(a, b packagesSet) []string {
	var ids []string
	for id := range a {
		if !b[id] {
			ids = append(ids, id)
		}
	}
	for id := range b {
		if !a[id] {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}
func (e Engine) choosePackages(ids []string) (packagesSet, error) {
	selected := packagesSet{}
	if len(ids) == 0 {
		return selected, nil
	}
	answer := "all"
	if !e.Dry && !e.Yes {
		fmt.Print("  Share Homebrew changes? [all / numbers e.g. 1,3 / local / cancel] (all) ")
		line, err := input.ReadString('\n')
		if err != nil {
			return nil, errors.New("no package selection, cancelled")
		}
		answer = strings.ToLower(strings.TrimSpace(line))
	}
	switch answer {
	case "", "all", "a":
		for _, id := range ids {
			selected[id] = true
		}
	case "local", "l", "none":
	default:
		for _, v := range strings.Split(answer, ",") {
			i, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || i < 1 || i > len(ids) {
				return nil, errors.New("cancelled. Choose all, local or comma-separated change numbers")
			}
			selected[ids[i-1]] = true
		}
	}
	return selected, nil
}
func (e Engine) planBrew(p *plan, s *State) (brewPlan, error) {
	var bp brewPlan
	text, tracked := p.baseline[software]
	if (!tracked && len(e.Standalone) == 0) || e.Manual || e.ManualPackages || e.Push || e.Pull || e.Daemon || e.Restore != "" {
		return bp, nil
	}
	var have packagesSet
	var err error
	if _, missing := exec.LookPath("brew"); tracked || missing == nil {
		have, err = inventory(e.Home)
		if err != nil {
			return bp, fmt.Errorf("Homebrew inventory unavailable (%w). Use --manual-packages for file-only sync or standalone --apply for vendor setup", err)
		}
	}
	bp.before = have
	bp.migrations, err = e.migrations(have, e.Verbose, false)
	if err != nil {
		return bp, err
	}
	if !tracked {
		return bp, nil
	}
	target, err := decodeSoftware(text)
	if err != nil {
		return bp, err
	}
	specs, err := e.providers()
	if err != nil {
		return bp, err
	}
	reserved := packagesSet{}
	rewrite := false
	for label, spec := range specs {
		for _, id := range spec.Brew {
			reserved[id] = true
			if target[id] {
				e.Say("  ↑ Stop sharing Homebrew %s · managed by standalone %s", id, label)
				delete(target, id)
				rewrite = true
			}
		}
	}
	prev := s.Brew
	first := prev == nil
	if first {
		prev = &brewState{Shared: packagesSet{}, Installed: maps.Clone(have)}
		// A paired v2.1 Mac can still receive removals from its verified manifest.
		old := p.local[software]
		if old.Exists && s.Base[software] == digest([]byte(resourceValue(old.Text, old.executable()))) {
			prev.Shared, err = decodeSoftware(old.Text)
			if err != nil {
				return bp, err
			}
		}
		for id := range target {
			if !have[id] {
				delete(prev.Shared, id)
			}
		}
		s.Brew = prev
	}
	if prev.Shared == nil || prev.Installed == nil {
		return bp, errors.New("invalid Homebrew baseline")
	}
	desired := maps.Clone(have)
	for _, id := range changes(prev.Shared, target) {
		desired.change(id, target[id])
	}
	if first {
		maps.Copy(desired, target)
	}
	for id := range reserved {
		delete(desired, id)
	}
	var candidates []string
	for _, id := range changes(prev.Installed, have) {
		if reserved[id] || have[id] == target[id] || prev.Shared[id] != target[id] {
			continue
		}
		candidates = append(candidates, id)
		verb := "Uninstalled"
		if have[id] {
			verb = "Installed"
		}
		e.Say("  ↑ %d. %s %s locally", len(candidates), verb, id)
	}
	selected, err := e.choosePackages(candidates)
	if err != nil {
		return bp, err
	}
	for _, id := range candidates {
		if selected[id] {
			target.change(id, have[id])
		} else {
			e.Say("  · Keep local only: %s", id)
		}
	}
	if rewrite || len(selected) > 0 {
		text, err = target.manifest()
		if err != nil {
			return bp, err
		}
		p.publish[software] = text
		p.write[software] = text
		p.baseline[software] = text
	}
	bp.recheck = len(candidates) > 0
	bp.next = &brewState{Shared: target, Installed: desired}
	var removals []string
	removeAt := -1
	for _, id := range changes(have, desired) {
		kind, name, _ := strings.Cut(id, " ")
		if (kind != "formula" && kind != "cask") || !packageName(name) {
			return bp, errors.New("invalid Homebrew baseline entry")
		}
		op := "uninstall"
		if desired[id] {
			op = "install"
		}
		if !reserved[id] {
			e.Say("  ↓ Homebrew will %s %s", op, id)
		}
		// Homebrew checks dependents against the whole uninstall request.
		// Removing zig on its own, for example, fails while zls is installed.
		if kind == "formula" && !desired[id] {
			if removeAt < 0 {
				removeAt = len(bp.actions)
			}
			removals = append(removals, name)
			continue
		}
		bp.actions = append(bp.actions, op+" --"+id)
	}
	if len(removals) > 0 {
		if config, ok := p.write[".config/mise/config.toml"]; ok {
			if err := checkMiseHandoff(config, removals); err != nil {
				return bp, err
			}
		}
		bp.actions = slices.Insert(bp.actions, removeAt, "uninstall --formula "+strings.Join(removals, " "))
	}
	return bp, nil
}

func checkMiseHandoff(config string, removals []string) error {
	var incoming struct{ Tools map[string]any }
	if _, err := toml.Decode(config, &incoming); err != nil {
		return fmt.Errorf("cannot check incoming mise config before Homebrew removals: %w", err)
	}
	tools := make(map[string]bool)
	for tool := range incoming.Tools {
		_, name, qualified := strings.Cut(tool, ":")
		if !qualified {
			name = tool
		}
		tools[name] = true
	}
	for _, name := range removals {
		name = name[strings.LastIndex(name, "/")+1:]
		if tools[name] {
			return fmt.Errorf("%s is moving from Homebrew to mise. Run dotfiles sync --manual-packages first, then dotfiles mise tools --apply and verify the replacement before retrying sync", name)
		}
	}
	return nil
}
func (bp brewPlan) check(home string) error {
	if bp.before == nil || (!bp.recheck && len(bp.actions)+len(bp.migrations) == 0) {
		return nil
	}
	actual, err := inventory(home)
	if err != nil {
		return err
	}
	if !maps.Equal(bp.before, actual) {
		return errors.New("Homebrew inventory changed. Retry sync")
	}
	return nil
}
func (e Engine) applyBrew(bp brewPlan) error {
	if len(bp.migrations) > 0 {
		if err := e.prepareStandalone(bp.migrations); err != nil {
			return err
		}
		if err := e.checkConfig(); err != nil {
			return err
		}
		if err := bp.check(e.Home); err != nil {
			return err
		}
		if bp.next == nil {
			return e.removeMigrated(bp.migrations)
		}
	}
	for _, action := range bp.actions {
		if err := runBrew(e.Home, action); err != nil {
			return err
		}
	}
	if err := e.finishStandalone(bp.migrations); err != nil {
		return err
	}
	if len(bp.actions) == 0 {
		return nil
	}
	actual, err := inventory(e.Home)
	if err != nil {
		return err
	}
	if !maps.Equal(actual, bp.next.Installed) {
		return errors.New("Homebrew inventory differs after apply. Review dotfiles diff and retry")
	}
	return nil
}
