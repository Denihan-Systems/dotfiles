package client

import (
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

type machinePlan struct {
	brew           brewPlan
	mise           []string
	enableFirewall bool
	system         string
	generation     int
	observations   []string
	bootstrap      *migration
}

func (m machine) engine() Engine {
	return Engine{Home: m.home, Config: m.config, Say: terminal.Say}
}

func (m machine) plan(state workstationState, evaluate bool, say func(string, ...any)) (machinePlan, error) {
	var p machinePlan
	desired, err := m.packages()
	if err != nil {
		return p, err
	}
	e := m.engine()
	e.Say = say
	var have packagesSet
	if _, err := exec.LookPath("brew"); len(desired)+len(state.Owned) > 0 || (err == nil && len(e.Standalone) > 0) {
		have, err = inventory(m.home)
		if err != nil {
			return p, fmt.Errorf("Homebrew inventory: %w", err)
		}
	}
	bp := &p.brew
	bp.before = have
	bp.migrations, err = e.migrations(have, false, false)
	if err != nil {
		return p, err
	}
	install := maps.Clone(have)
	for id := range state.Owned {
		if slices.Contains(m.spec.External, id) {
			continue
		}
		if !desired[id] {
			delete(install, id)
		}
	}
	for _, step := range bp.migrations {
		for _, id := range step.remove {
			delete(install, id)
		}
	}
	maps.Copy(install, desired)
	bp.next = &brewState{Shared: desired, Installed: install}
	if err := bp.orderActions(say, nil); err != nil {
		return p, err
	}
	if m.firewall != nil {
		enabled, err := m.firewall.enabled()
		if err != nil {
			return p, err
		}
		if !enabled {
			p.enableFirewall = true
			say("  ↑ Enable macOS application firewall · requires administrator approval")
		}
	}
	if m.spec.Mise != "" {
		for i := range bp.migrations {
			if bp.migrations[i].label == "mise" && bp.migrations[i].install {
				p.bootstrap = &bp.migrations[i]
				say("  · Install standalone mise first, then replan before any removals")
				return p, nil
			}
		}
		if evaluate {
			p.mise, err = m.planMise(func(format string, args ...any) {
				p.observations = append(p.observations, fmt.Sprintf(format, args...))
				say(format, args...)
			})
			if err != nil {
				return p, err
			}
		} else {
			say("  ? mise · review inputs before plan --evaluate")
		}
	}
	if m.darwin != nil {
		if evaluate {
			p.system, p.generation, err = m.darwin.plan()
			if err != nil {
				return p, err
			}
			if p.system != "" {
				say("  ↑ Build %s · privileged activation requires --activate", p.system)
			}
		} else {
			say("  ? nix-darwin %s · review inputs before plan --evaluate", m.spec.Darwin)
		}
	}
	if runtime.GOOS != "darwin" && (m.spec.Darwin != "" || m.spec.MacOS || m.spec.LaunchAgents || m.spec.manageFirewall()) {
		say("  · Skipping macOS settings on %s", runtime.GOOS)
	}
	return p, nil
}

func (p machinePlan) changed() bool {
	return len(p.brew.actions)+len(p.brew.migrations)+len(p.mise) > 0 || p.system != "" || p.enableFirewall
}

func reconcileWorkstation(home, host string, apply, yes, evaluate, activate bool, ask func() bool) error {
	m, err := inspectMachine(home, host)
	if err != nil {
		return err
	}
	s, err := loadWorkstationState(home, host)
	if err != nil {
		return err
	}
	terminal.Say("Dotfiles  ·  workstation %s", host)
	if s.Pending != "" {
		terminal.Say("  · Rechecking interrupted step %s", s.Pending)
	}
	changed := !maps.Equal(m.inputs, s.Inputs)
	if changed {
		files := maps.Clone(m.inputs)
		maps.Copy(files, s.Inputs)
		for _, path := range slices.Sorted(maps.Keys(files)) {
			if m.inputs[path] != s.Inputs[path] {
				terminal.Say("  · Review ~/%s", path)
			}
		}
	}
	if _, err = m.packages(); err != nil {
		return err
	}
	needsEval := m.spec.Mise != "" || m.darwin != nil
	if needsEval && changed && apply && !yes {
		terminal.Say("  Evaluate these inputs? mise templates can run commands.")
		if !ask() {
			return errors.New("evaluation cancelled")
		}
		if err = m.recheck(); err != nil {
			return err
		}
	}
	evaluate = evaluate || !changed || apply || !needsEval
	p, err := m.plan(s, evaluate, terminal.Say)
	if err != nil {
		return err
	}
	if !apply {
		if evaluate && !p.changed() {
			terminal.Say("  ✓ No changes planned")
		}
		terminal.Say("  Preview only. No workstation changes applied.")
		return nil
	}
	if (p.changed() || changed) && !yes && !ask() {
		return errors.New("cancelled")
	}
	if err = m.recheck(); err != nil {
		return err
	}
	if p.changed() || changed {
		again, err := m.plan(s, true, func(string, ...any) {})
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(p, again) {
			return errors.New("workstation plan changed during review. Retry")
		}
	}
	if p.bootstrap != nil {
		if err = m.engine().prepareStandalone([]migration{*p.bootstrap}); err != nil {
			return err
		}
		if err = m.recheck(); err != nil {
			return err
		}
		return reconcileWorkstation(home, host, apply, yes, evaluate, activate, ask)
	}
	ownedBefore := maps.Clone(s.Owned)
	if err = m.execute(p, &s, activate, ask); err != nil {
		return err
	}
	if err = m.recheck(); err != nil {
		return err
	}
	if p.changed() {
		final, err := m.plan(s, true, terminal.Say)
		if err != nil {
			return err
		}
		if final.changed() {
			return errors.New("workstation still differs. Review dotfiles plan")
		}
	}
	if changed || p.changed() || s.Pending != "" || !maps.Equal(s.Owned, ownedBefore) {
		s.Inputs = m.inputs
		s.Pending = ""
		if err = s.save(home, host); err != nil {
			return err
		}
	}
	terminal.Say("  ✓ Workstation %s verified", host)
	return nil
}

func (m machine) execute(p machinePlan, s *workstationState, activate bool, ask func() bool) error {
	checkpoint := func(step string) error {
		if err := m.recheck(); err != nil {
			return err
		}
		s.Pending = step
		return s.save(m.home, m.host)
	}
	e := m.engine()
	bp := p.brew
	if p.enableFirewall {
		terminal.Say("  Enable the macOS application firewall with administrator privileges?")
		if !ask() {
			return errors.New("firewall activation cancelled")
		}
		if err := checkpoint("enable macOS firewall"); err != nil {
			return err
		}
		if err := m.firewall.enable(); err != nil {
			return err
		}
	}
	if len(bp.migrations) > 0 {
		if err := checkpoint("standalone"); err != nil {
			return err
		}
		if err := e.prepareStandalone(bp.migrations); err != nil {
			return err
		}
	}
	expected := maps.Clone(bp.before)
	for len(bp.actions) > 0 {
		id, ok := strings.CutPrefix(bp.actions[0], "install --")
		if !ok {
			break
		}
		if err := checkpoint("install " + id); err != nil {
			return err
		}
		if err := runBrew(m.home, bp.actions[0]); err != nil {
			return err
		}
		actual, err := inventory(m.home)
		if err != nil {
			return err
		}
		expected[id] = true
		if !maps.Equal(actual, expected) {
			return errors.New("unexpected Homebrew inventory after install. Removals deferred")
		}
		s.Owned[id] = true
		if err := s.save(m.home, m.host); err != nil {
			return err
		}
		bp.actions = bp.actions[1:]
	}
	for _, action := range p.mise {
		if err := checkpoint(action); err != nil {
			return err
		}
		if err := m.runMise(action); err != nil {
			return err
		}
	}
	if m.spec.Mise != "" && (len(p.mise) > 0 || len(bp.retire) > 0) {
		left, err := m.planMise(terminal.Say)
		if err != nil {
			return err
		}
		if len(left) > 0 {
			return errors.New("mise still differs. Removals deferred")
		}
		if err := m.recordMise(); err != nil {
			return err
		}
	}
	if p.system != "" {
		if err := checkpoint("nix-darwin build"); err != nil {
			return err
		}
		if err := m.switchDarwin(p, s, activate, ask); err != nil {
			return err
		}
	}
	specs, err := e.providers()
	if err != nil {
		return err
	}
	for _, label := range slices.Sorted(maps.Keys(specs)) {
		x := specs[label]
		if err := e.verifyStandalone(migration{label: label, path: filepath.Join(m.home, x.Path), spec: x}); err != nil {
			return err
		}
	}
	if len(bp.actions)+len(bp.migrations) > 0 {
		if err := checkpoint("retire old providers"); err != nil {
			return err
		}
		migrations := bp.migrations
		bp.migrations = nil
		bp.before = expected
		if err := e.applyBrew(bp); err != nil {
			return err
		}
		if err := e.finishStandalone(migrations); err != nil {
			return err
		}
	}
	for id := range s.Owned {
		if !bp.next.Shared[id] {
			delete(s.Owned, id)
		}
	}
	return nil
}
