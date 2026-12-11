package bootstrap

// NixConfContent returns the contents for /etc/nix/nix.conf suitable for
// bootstrapping nix inside an existing container.
func NixConfContent() string {
	return `build-users-group = nixbld
experimental-features = nix-command flakes
sandbox = false
filter-syscalls = false
sandbox-fallback = true
max-substitution-jobs = 16
http-connections = 16
trusted-users = root *
extra-substituters = https://nix-community.cachix.org
extra-trusted-public-keys = nix-community.cachix.org-1:mB9FSh9qf2dCimDSUo8Zy7bkq5CX+/rkCWyvRCYg3Fs=
`
}

// devcellToolsPkgs is the canonical list of packages installed into the
// devcell-tools profile. Shared between the bootstrap and the build.
var devcellToolsPkgs = []string{
	"nixpkgs#shadow",
	"nixpkgs#sudo",
	"nixpkgs#gosu",
	"nixpkgs#tini",
	"nixpkgs#docker-client",
	"nixpkgs#zsh",
	"nixpkgs#bash",
	"nixpkgs#git",
	"nixpkgs#curl",
	"nixpkgs#openssl",
	"nixpkgs#procps",
	"nixpkgs#iproute2",
	"nixpkgs#util-linux",
	"nixpkgs#nix-ld",
	"nixpkgs#cacert",
	"nixpkgs#glibcLocales",
	"nixpkgs#fontconfig^out",
	"nixpkgs#getent",
	"nixpkgs#jq",
}
