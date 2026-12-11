package nixhome

import (
	"fmt"
	"net/url"
	"strings"
)

// FlakeRef holds the parsed components of a git-hosted flake reference.
// It can produce multiple URL formats for the same repository, enabling
// fallback when one transport is unavailable (e.g. GitHub API rate limits).
type FlakeRef struct {
	Host  string // e.g. "github.com"
	Owner string // e.g. "devcell-sh"
	Repo  string // e.g. "home"
	Ref   string // branch or tag, empty if unspecified
}

// ParseFlakeRef parses a flake reference in any of these formats:
//   - "github:owner/repo/ref"
//   - "github:owner/repo"
//   - "git+https://host/owner/repo?ref=main"
//   - "git+https://host/owner/repo.git?ref=main"
//   - "https://host/owner/repo"
//   - "https://host/owner/repo.git"
func ParseFlakeRef(s string) (FlakeRef, error) {
	if strings.HasPrefix(s, "github:") {
		return parseGitHubShorthand(s)
	}
	if strings.HasPrefix(s, "git+https://") || strings.HasPrefix(s, "https://") {
		return parseHTTPS(s)
	}
	return FlakeRef{}, fmt.Errorf("unsupported flake ref format: %q (expected github: or https://)", s)
}

func parseGitHubShorthand(s string) (FlakeRef, error) {
	rest := strings.TrimPrefix(s, "github:")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return FlakeRef{}, fmt.Errorf("invalid github shorthand: %q", s)
	}
	fr := FlakeRef{
		Host:  "github.com",
		Owner: parts[0],
		Repo:  parts[1],
	}
	if len(parts) == 3 && parts[2] != "" {
		fr.Ref = parts[2]
	}
	return fr, nil
}

func parseHTTPS(s string) (FlakeRef, error) {
	raw := strings.TrimPrefix(s, "git+")
	u, err := url.Parse(raw)
	if err != nil {
		return FlakeRef{}, fmt.Errorf("invalid URL %q: %w", s, err)
	}
	path := strings.TrimPrefix(u.Path, "/")
	path = strings.TrimSuffix(path, ".git")
	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return FlakeRef{}, fmt.Errorf("URL missing owner/repo: %q", s)
	}
	fr := FlakeRef{
		Host:  u.Host,
		Owner: parts[0],
		Repo:  parts[1],
	}
	if ref := u.Query().Get("ref"); ref != "" {
		fr.Ref = ref
	}
	return fr, nil
}

// NixGitHub returns the nix github: flake input format.
// Uses the GitHub API (subject to rate limits without a token).
func (fr FlakeRef) NixGitHub() string {
	s := fmt.Sprintf("github:%s/%s", fr.Owner, fr.Repo)
	if fr.Ref != "" {
		s += "/" + fr.Ref
	}
	return s
}

// GitHTTPS returns a git+https:// flake input format.
// Uses git protocol directly, avoiding the GitHub API.
func (fr FlakeRef) GitHTTPS() string {
	s := fmt.Sprintf("git+https://%s/%s/%s", fr.Host, fr.Owner, fr.Repo)
	if fr.Ref != "" {
		s += "?ref=" + fr.Ref
	}
	return s
}

// TarballURL returns the archive download URL for the ref.
// Pure HTTP download, no git or API access needed.
func (fr FlakeRef) TarballURL() string {
	ref := fr.Ref
	if ref == "" {
		ref = "HEAD"
	}
	return fmt.Sprintf("https://%s/%s/%s/archive/%s.tar.gz", fr.Host, fr.Owner, fr.Repo, ref)
}

// FallbackChain returns URL formats in order of preference:
// 1. github: (fastest, needs API access)
// 2. git+https:// (needs git, no API)
// 3. tarball (pure HTTP, always works)
func (fr FlakeRef) FallbackChain() []string {
	return []string{
		fr.NixGitHub(),
		fr.GitHTTPS(),
		fr.TarballURL(),
	}
}
