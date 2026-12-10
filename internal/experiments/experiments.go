package experiments

import "strings"

// Where an experiment can be switched on.
const (
	Flag = "--experimental"       // comma-separated names
	Env  = "DEVCELL_EXPERIMENTAL" // comma-separated names
	Key  = "[cell] experimental"  // TOML list or comma-separated string
)

// The registered experiments. Add a new one here and in all, then run
// `task docs:experimental`.
var (
	// Cage wraps the run in a host tmux session with a one-line bottom bar.
	Cage = Experiment{
		Name:    "ui-cage",
		Summary: "one-line bottom bar (workspace, cell name, clocks) drawn by a host tmux session around the agent",
		Doc:     "docs/cage.md",
		Ticket:  "CELL-655",
	}
	// BootPopup renders the boot panel in a tmux popup that closes before
	// the agent starts. Needs Cage.
	BootPopup = Experiment{
		Name:    "ui-boot-popup",
		Summary: "boot panel in a centred tmux popup, closed before the agent starts (needs ui-cage)",
		Doc:     "docs/cage.md",
		Ticket:  "CELL-657",
	}
	// Windows is the Windows guest: --os windows or winpe, engine winkit.
	Windows = Experiment{
		Name:    "engine-windows",
		Summary: "Windows guest (--os windows or winpe): a Windows PE + WSL VM run by the winkit engine on vz or QEMU",
		Doc:     "README.md#engines-and-guests",
	}
	// SharedCache enables the unified storage subsystem: shared build-tool
	// caches (Go, npm, uv) across cells via host-side bind mounts.
	SharedCache = Experiment{
		Name:    "storage-unified",
		Summary: "unified shared cache: Go mod/build, npm, uv and winkit caches shared across cells via host bind mounts",
	}
	// NoNixVolume enables --no-nix-volume on `cell build`: bake nix into
	// the image filesystem instead of mounting a Docker named volume.
	NoNixVolume = Experiment{
		Name:    "build-no-nix-volume",
		Summary: "cell build --no-nix-volume: bake nix into the image filesystem instead of a Docker named volume",
	}
	// Doctor enables `cell doctor`: a full-screen interactive TUI dashboard
	// for browsing disk usage, nix closures, running cells, and system health.
	Doctor = Experiment{
		Name:    "ui-doctor",
		Summary: "cell doctor: interactive TUI dashboard with disk breakdown, nix closure explorer, and service health",
		Ticket:  "CELL-671",
	}
	// Bootstrap enables `cell bootstrap`: install the full devcell nix
	// environment into an existing Linux container at runtime.
	Bootstrap = Experiment{
		Name:    "engine-bootstrap",
		Summary: "cell bootstrap: install nix, home-manager, system tools, and s6 services into an existing Linux container",
	}
)

// all is the iteration order for List, docs and error messages.
var all = []Experiment{Cage, BootPopup, Windows, SharedCache, NoNixVolume, Doctor, Bootstrap}

// List returns every registered experiment, active or not.
func List() []Experiment { return append([]Experiment(nil), all...) }

// Lookup finds the experiment named name.
func Lookup(name string) (Experiment, bool) {
	for _, x := range all {
		if x.Name == name {
			return x, true
		}
	}
	return Experiment{}, false
}

// Names lists the names of the experiments that can be enabled.
func Names() []string {
	var names []string
	for _, x := range all {
		if x.State == Active {
			names = append(names, x.Name)
		}
	}
	return names
}

// Set is the resolved set of enabled experiments.
type Set map[string]bool

// Enabled reports whether x is on.
func (s Set) Enabled(x Experiment) bool { return s[x.Name] }

// Any reports whether at least one experiment is enabled.
func (s Set) Any() bool {
	for _, on := range s {
		if on {
			return true
		}
	}
	return false
}

// Resolve unions the --experimental flag value (comma-separated) with the
// names the config resolved from [cell] experimental and DEVCELL_EXPERIMENTAL
// (cfg.CellSection.ResolvedExperimental; the environment is read there, like
// every other devcell option). Unknown names are an *UnknownError, inactive
// ones an *InactiveError, so a typo or a stale setting cannot silently leave
// a feature off.
func Resolve(flagCSV string, configured []string) (Set, error) {
	set := Set{}
	add := func(source string, names []string) error {
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			x, ok := Lookup(n)
			if !ok {
				return &UnknownError{Source: source, Name: n}
			}
			if x.State != Active {
				return &InactiveError{Experiment: x}
			}
			set[n] = true
		}
		return nil
	}
	if err := add(Flag, strings.Split(flagCSV, ",")); err != nil {
		return nil, err
	}
	if err := add(Key+" or "+Env, configured); err != nil {
		return nil, err
	}
	return set, nil
}

// Require returns a *RequiredError naming what (e.g. "the windows guest")
// unless x is enabled in s. It is the one-line gate for a code path that
// needs an experiment.
func Require(s Set, x Experiment, what string) error {
	if s.Enabled(x) {
		return nil
	}
	return &RequiredError{What: what, Experiment: x}
}
