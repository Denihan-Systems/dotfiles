package client

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFirewallSelection(t *testing.T) {
	e := workstationHome(t)
	put(t, e, workstationFile, `[profiles.mac]
firewall = true
[hosts.pro]
profile = "mac"
[hosts.neo]
profile = "mac"
firewall = false
[hosts.other]
`)
	for _, name := range []string{"pro", "neo", "other"} {
		m, err := inspectMachine(e.Home, name)
		must(t, err)
		if m.spec.manageFirewall() != (name == "pro") || (m.firewall != nil) != (runtime.GOOS == "darwin" && name == "pro") {
			t.Fatalf("incorrect firewall selection for %s", name)
		}
		if name != "pro" || runtime.GOOS != "darwin" {
			out, err := captureMaintenance(t, "plan", "--host", name)
			must(t, err)
			if !strings.Contains(out, "No changes planned") || (name == "pro" && !strings.Contains(out, "Skipping macOS")) {
				t.Fatal(out)
			}
		}
	}
	put(t, e, workstationFile, "[hosts.pro]\nfirewall=true\ndarwin='.config/system#pro'\n")
	fails(t, Run([]string{"plan", "--host", "pro"}), "nix-darwin")
	put(t, e, workstationFile, "[hosts.pro]\nfirewall=true\nexternal=['preference com.apple.alf/globalstate']\n")
	fails(t, Run([]string{"plan", "--host", "pro"}), "conflicting owners")
}

func TestFirewallPlanAndActivation(t *testing.T) {
	e := workstationHome(t)
	const spec = "[hosts.pro]\nfirewall=true\n"
	put(t, e, workstationFile, spec)
	must(t, Run([]string{"host", "pro"}))
	testProgram(t, e, "socketfilterfw", `
test "$*" = "--getglobalstate"
read -r state < "$HOME/state"
echo "Firewall status. (State = $state)"`)
	testProgram(t, e, "sudo", `
test "$*" = "-- $HOME/bin/socketfilterfw --setglobalstate on"
echo enable >> "$HOME/actions"
if [ ! -f "$HOME/blocked" ]; then echo 1 > "$HOME/state"; fi`)
	m, err := inspectMachine(e.Home, "pro")
	must(t, err)
	m.firewall = &applicationFirewall{filepath.Join(e.Home, "bin/socketfilterfw"), filepath.Join(e.Home, "bin/sudo")}
	s := workstationState{Owned: packagesSet{}}
	plan := func() (machinePlan, error) { return m.plan(s, false, func(string, ...any) {}) }
	put(t, e, "state", "unknown\n")
	_, err = plan()
	fails(t, err, "unexpected")
	put(t, e, "state", "0\n")
	p, err := plan()
	must(t, err)
	if !p.changed() || !p.enableFirewall {
		t.Fatal("missing activation")
	}
	fails(t, m.execute(p, &s, false, func() bool { return false }), "cancelled")
	fails(t, m.execute(p, &s, false, func() bool { put(t, e, workstationFile, "[hosts.pro]\n"); return true }), "inputs changed")
	put(t, e, workstationFile, spec)
	yes := func() bool { return true }
	put(t, e, "state", "2\n")
	must(t, m.execute(p, &s, false, yes))
	if _, err := os.Stat(filepath.Join(e.Home, "actions")); !os.IsNotExist(err) {
		t.Fatal("unexpected privileged action")
	}
	put(t, e, "state", "0\n")
	put(t, e, "blocked", "")
	fails(t, m.execute(p, &s, false, yes), "still disabled")
	must(t, os.Remove(filepath.Join(e.Home, "blocked")))
	must(t, m.execute(p, &s, false, yes))
	expect(t, e, "actions", "enable\nenable\n")
	for _, state := range []string{"1\n", "2\n"} {
		put(t, e, "state", state)
		again, err := plan()
		must(t, err)
		if again.changed() {
			t.Fatal("would change an enabled firewall")
		}
	}
}
