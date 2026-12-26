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
	migrations      []migration
	before          packagesSet
	next            *brewState
	actions, retire []string
	recheck         bool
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
	if (!tracked && len(e.Standalone) == 0 && (e.catalog == nil || len(e.catalog.Standalone) == 0)) || e.Manual || e.ManualPackages || e.Push || e.Pull || e.Daemon || e.Restore != "" {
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
			// A private recipe only authorizes a local migration. Keep the
			// shared fallback for peers which cannot install this tool.
			if target[id] && e.Standalone[label] != "" && bundled.byLabel[label].Label != "" {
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
	if err := bp.orderActions(e.Say, reserved); err != nil {
		return bp, err
	}
	if len(bp.retire) > 0 {
		for label, spec := range specs {
			if spec.Path == "" && !spec.hasUpdate() {
				return bp, fmt.Errorf("Homebrew kept: no local installer for %s. Review the removal or sync --manual-packages", label)
			}
		}
		if err := guardMise(e.Home, p.write, bp.retire); err != nil {
			return bp, err
		}
	}
	return bp, nil
}

// Additions and removals are separate phases. Even a successful brew install
// must show up in the inventory before it can authorize a removal.
func (bp *brewPlan) orderActions(say func(string, ...any), reserved packagesSet) error {
	var formulae []string
	want := bp.next.Installed
	for _, id := range changes(bp.before, want) {
		kind, name, _ := strings.Cut(id, " ")
		if (kind != "formula" && kind != "cask") || !packageName(name) {
			return errors.New("invalid Homebrew baseline entry")
		}
		if want[id] {
			say("  ↓ Homebrew will install %s", id)
			bp.actions = append(bp.actions, "install --"+id)
		} else {
			bp.retire = append(bp.retire, id)
		}
	}
	for _, id := range bp.retire {
		if !reserved[id] {
			say("  ↓ Homebrew will uninstall %s", id)
		}
		if name, ok := strings.CutPrefix(id, "formula "); ok {
			// Check dependents against the entire removal request.
			formulae = append(formulae, name)
		} else {
			bp.actions = append(bp.actions, "uninstall --"+id)
		}
	}
	if len(formulae) > 0 {
		bp.actions = append(bp.actions, "uninstall --formula "+strings.Join(formulae, " "))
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
	expected := maps.Clone(bp.before)
	checked := false
	for _, action := range bp.actions {
		if id, ok := strings.CutPrefix(action, "install --"); ok {
			expected[id] = true
		} else if !checked {
			if err := e.checkConfig(); err != nil {
				return err
			}
			actual, err := inventory(e.Home)
			if err != nil {
				return err
			}
			if !maps.Equal(actual, expected) {
				return errors.New("Homebrew inventory differs before removal. Old packages kept")
			}
			if err := guardMise(e.Home, nil, bp.retire); err != nil {
				return err
			}
			checked = true
		}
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
