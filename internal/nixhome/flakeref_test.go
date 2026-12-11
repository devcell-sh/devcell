package nixhome

import "testing"

func TestParseFlakeRef_GitHub(t *testing.T) {
	fr, err := ParseFlakeRef("github:devcell-sh/home/v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if fr.Host != "github.com" {
		t.Errorf("host = %q, want github.com", fr.Host)
	}
	if fr.Owner != "devcell-sh" {
		t.Errorf("owner = %q, want devcell-sh", fr.Owner)
	}
	if fr.Repo != "home" {
		t.Errorf("repo = %q, want home", fr.Repo)
	}
	if fr.Ref != "v1.0.0" {
		t.Errorf("ref = %q, want v1.0.0", fr.Ref)
	}
}

func TestParseFlakeRef_GitHubNoRef(t *testing.T) {
	fr, err := ParseFlakeRef("github:devcell-sh/home")
	if err != nil {
		t.Fatal(err)
	}
	if fr.Ref != "" {
		t.Errorf("ref = %q, want empty", fr.Ref)
	}
}

func TestParseFlakeRef_GitHTTPS(t *testing.T) {
	fr, err := ParseFlakeRef("git+https://github.com/devcell-sh/home.git?ref=main")
	if err != nil {
		t.Fatal(err)
	}
	if fr.Host != "github.com" {
		t.Errorf("host = %q, want github.com", fr.Host)
	}
	if fr.Owner != "devcell-sh" {
		t.Errorf("owner = %q, want devcell-sh", fr.Owner)
	}
	if fr.Repo != "home" {
		t.Errorf("repo = %q, want home", fr.Repo)
	}
	if fr.Ref != "main" {
		t.Errorf("ref = %q, want main", fr.Ref)
	}
}

func TestParseFlakeRef_HTTPS(t *testing.T) {
	fr, err := ParseFlakeRef("https://github.com/devcell-sh/home")
	if err != nil {
		t.Fatal(err)
	}
	if fr.Owner != "devcell-sh" || fr.Repo != "home" {
		t.Errorf("owner/repo = %s/%s", fr.Owner, fr.Repo)
	}
}

func TestParseFlakeRef_LocalPath(t *testing.T) {
	_, err := ParseFlakeRef("/opt/nixhome")
	if err == nil {
		t.Error("local paths should return an error")
	}
}

func TestFlakeRef_NixGitHub(t *testing.T) {
	fr := FlakeRef{Host: "github.com", Owner: "devcell-sh", Repo: "home", Ref: "v1.0.0"}
	got := fr.NixGitHub()
	want := "github:devcell-sh/home/v1.0.0"
	if got != want {
		t.Errorf("NixGitHub() = %q, want %q", got, want)
	}
}

func TestFlakeRef_NixGitHub_NoRef(t *testing.T) {
	fr := FlakeRef{Host: "github.com", Owner: "devcell-sh", Repo: "home"}
	got := fr.NixGitHub()
	want := "github:devcell-sh/home"
	if got != want {
		t.Errorf("NixGitHub() = %q, want %q", got, want)
	}
}

func TestFlakeRef_GitHTTPS(t *testing.T) {
	fr := FlakeRef{Host: "github.com", Owner: "devcell-sh", Repo: "home", Ref: "main"}
	got := fr.GitHTTPS()
	want := "git+https://github.com/devcell-sh/home?ref=main"
	if got != want {
		t.Errorf("GitHTTPS() = %q, want %q", got, want)
	}
}

func TestFlakeRef_TarballURL(t *testing.T) {
	fr := FlakeRef{Host: "github.com", Owner: "devcell-sh", Repo: "home", Ref: "v1.0.0"}
	got := fr.TarballURL()
	want := "https://github.com/devcell-sh/home/archive/v1.0.0.tar.gz"
	if got != want {
		t.Errorf("TarballURL() = %q, want %q", got, want)
	}
}

func TestFlakeRef_TarballURL_NoRef(t *testing.T) {
	fr := FlakeRef{Host: "github.com", Owner: "devcell-sh", Repo: "home"}
	got := fr.TarballURL()
	want := "https://github.com/devcell-sh/home/archive/HEAD.tar.gz"
	if got != want {
		t.Errorf("TarballURL() = %q, want %q", got, want)
	}
}

func TestFlakeRef_FallbackChain(t *testing.T) {
	fr := FlakeRef{Host: "github.com", Owner: "devcell-sh", Repo: "home", Ref: "main"}
	chain := fr.FallbackChain()
	if len(chain) != 3 {
		t.Fatalf("chain length = %d, want 3", len(chain))
	}
	if chain[0] != fr.NixGitHub() {
		t.Errorf("chain[0] = %q, want NixGitHub", chain[0])
	}
	if chain[1] != fr.GitHTTPS() {
		t.Errorf("chain[1] = %q, want GitHTTPS", chain[1])
	}
	if chain[2] != fr.TarballURL() {
		t.Errorf("chain[2] = %q, want TarballURL", chain[2])
	}
}

func TestParseFlakeRef_Roundtrip(t *testing.T) {
	orig := "github:devcell-sh/home/v1.0.0"
	fr, err := ParseFlakeRef(orig)
	if err != nil {
		t.Fatal(err)
	}
	if got := fr.NixGitHub(); got != orig {
		t.Errorf("roundtrip: %q != %q", got, orig)
	}
}
