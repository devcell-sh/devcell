package bootstrap

import (
	"fmt"
	"strings"
)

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

// InstallNixScript returns a shell script that installs nix via the
// Determinate Systems installer if nix is not already present.
// Detects whether systemd is available and uses --init none in containers.
func InstallNixScript() string {
	return `# Install nix if not present
if command -v nix >/dev/null 2>&1 && nix store ping >/dev/null 2>&1; then
  echo "[bootstrap] nix already installed and healthy, skipping"
else
  echo "[bootstrap] installing nix..."
  _INIT_FLAG=""
  if ! pidof systemd >/dev/null 2>&1 && ! [ -d /run/systemd/system ]; then
    _INIT_FLAG="--init none"
    echo "[bootstrap] no systemd detected, using --init none"
  fi
  curl -sSf -L https://install.determinate.systems/nix | sh -s -- install linux --no-confirm $_INIT_FLAG
  # Source nix profile so nix is on PATH for subsequent steps
  if [ -f /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh ]; then
    . /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
  fi
  export PATH="/nix/var/nix/profiles/default/bin:$PATH"
fi
`
}

// WriteNixConfScript returns a shell script that writes nix.conf to both
// /etc/nix/ and /opt/devcell/.config/nix/.
func WriteNixConfScript() string {
	return fmt.Sprintf(`# Write nix.conf
echo "[bootstrap] writing nix.conf..."
mkdir -p /etc/nix /opt/devcell/.config/nix
cat > /etc/nix/nix.conf <<'NIXCONF'
%sNIXCONF
cp /etc/nix/nix.conf /opt/devcell/.config/nix/nix.conf
`, NixConfContent())
}

// CreateDevcellUserScript returns a shell script that creates the devcell
// user (uid 1000) and build users if they don't exist.
func CreateDevcellUserScript() string {
	return `# Create devcell user and nix build users
echo "[bootstrap] setting up users..."
if ! id -u devcell >/dev/null 2>&1; then
  echo "devcell:x:1000:1000:devcell:/opt/devcell:/bin/sh" >> /etc/passwd
  echo "usergroup:x:1000:devcell" >> /etc/group
  echo "devcell:!:1::::::" >> /etc/shadow 2>/dev/null || true
  echo "devcell ALL=(ALL) NOPASSWD:ALL" >> /etc/sudoers 2>/dev/null || true
fi
if ! grep -q nixbld /etc/group 2>/dev/null; then
  echo "nixbld:x:30000:" >> /etc/group
fi
if ! grep -q nixbld1 /etc/passwd 2>/dev/null; then
  for i in $(seq 1 8); do
    echo "nixbld${i}:x:$((30000+i)):30000:Nix build user ${i}:/var/empty:/bin/false" >> /etc/passwd
  done
fi
mkdir -p /opt/devcell/.config/nix /opt/devcell/.local/state/nix/profiles /var/empty
chown -R 1000:1000 /opt/devcell 2>/dev/null || true
`
}

// StartNixDaemonScript returns a shell script that starts nix-daemon and
// waits for it to be ready.
func StartNixDaemonScript() string {
	return `# Start nix-daemon
echo "[bootstrap] starting nix-daemon..."
if [ -S /nix/var/nix/daemon-socket/socket ]; then
  rm -f /nix/var/nix/daemon-socket/socket
fi
nix-daemon &
export NIX_REMOTE=daemon
for i in 1 2 3 4 5 6 7 8 9 10; do
  nix store ping >/dev/null 2>&1 && break
  sleep 1
done
if ! nix store ping >/dev/null 2>&1; then
  echo "[bootstrap] ERROR: nix-daemon did not start" >&2
  exit 1
fi
echo "[bootstrap] nix-daemon ready"
`
}

// InstallHomeManagerScript returns a shell script that installs home-manager.
func InstallHomeManagerScript() string {
	return `# Install home-manager
if command -v home-manager >/dev/null 2>&1; then
  echo "[bootstrap] home-manager already available"
else
  echo "[bootstrap] installing home-manager..."
  HM_CACHED=$(find /nix/store -maxdepth 1 -name "*home-manager-0-*" -type d 2>/dev/null | head -1)
  if [ -n "$HM_CACHED" ] && [ -x "$HM_CACHED/bin/home-manager" ]; then
    echo "[bootstrap] using cached home-manager: $HM_CACHED"
    export PATH="$HM_CACHED/bin:$PATH"
  else
    HM_PATH=$(nix build nixpkgs#home-manager --no-link --print-out-paths 2>/dev/null)
    export PATH="$HM_PATH/bin:$PATH"
  fi
fi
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

// InstallDevcellToolsScript returns a shell script that installs system
// tools into /nix/var/nix/profiles/devcell-tools, then sets up nix-ld
// before adding the tools to PATH (nix-store binaries use nix-ld as
// their ELF interpreter).
func InstallDevcellToolsScript() string {
	pkgs := strings.Join(devcellToolsPkgs, " \\\n      ")
	return fmt.Sprintf(`# Install devcell system tools
if [ -x /nix/var/nix/profiles/devcell-tools/bin/jq ] && \
   ! /nix/var/nix/profiles/devcell-tools/bin/jq --version >/dev/null 2>&1; then
  echo "[bootstrap] stale devcell-tools profile, reinstalling..."
  rm -f /nix/var/nix/profiles/devcell-tools /nix/var/nix/profiles/devcell-tools-*-link
fi
if [ -x /nix/var/nix/profiles/devcell-tools/bin/tini ]; then
  echo "[bootstrap] system tools already installed, skipping"
else
  echo "[bootstrap] installing system tools..."
  nix profile install --profile /nix/var/nix/profiles/devcell-tools \
      %s
fi

# Set up nix-ld BEFORE adding devcell-tools to PATH: nix-store binaries
# use nix-ld as their ELF interpreter at /lib/ld-linux-*.so.*.
echo "[bootstrap] setting up nix-ld..."
NIX_LD_BIN=$(find /nix/store -maxdepth 2 -name "nix-ld" -path "*/bin/nix-ld" -not -path "*/profile*" 2>/dev/null | head -1)
if [ -n "$NIX_LD_BIN" ] && [ -f "$NIX_LD_BIN" ]; then
  mkdir -p /lib /lib64
  ln -sfn "$NIX_LD_BIN" /lib/ld-linux-aarch64.so.1 2>/dev/null || true
  ln -sfn "$NIX_LD_BIN" /lib64/ld-linux-x86-64.so.2 2>/dev/null || true
  mkdir -p /opt/devcell/.local/bin
  cp "$NIX_LD_BIN" /opt/devcell/.local/bin/nix-ld
  chmod 755 /opt/devcell/.local/bin/nix-ld
  echo "[bootstrap] nix-ld installed: $NIX_LD_BIN"
else
  echo "[bootstrap] warning: nix-ld binary not found in nix store"
fi

export PATH="/nix/var/nix/profiles/devcell-tools/bin:$PATH"
`, pkgs)
}

// HomeManagerSwitchScript returns a shell script that runs home-manager
// switch with the given flake path, target, and arch suffix.
func HomeManagerSwitchScript(flakePath, hmTarget, archSuffix string) string {
	return fmt.Sprintf(`# Run home-manager switch
echo "[bootstrap] running home-manager switch..."
export HOME=/opt/devcell
export USER=devcell
# sudo shim for home-manager activate
mkdir -p /usr/local/bin
printf '#!/bin/sh\nexec "$@"\n' > /usr/local/bin/sudo && chmod +x /usr/local/bin/sudo
ln -sf /usr/local/bin/sudo /usr/bin/sudo 2>/dev/null || true
export PATH="/usr/local/bin:/opt/devcell/.local/state/nix/profiles/profile/bin:$PATH"

home-manager switch --flake %s#devcell-%s%s

# Resolve and pin the profile
HM_PROFILE=$(readlink -f /opt/devcell/.local/state/nix/profiles/profile 2>/dev/null)
if [ -z "$HM_PROFILE" ] || [ ! -d "$HM_PROFILE" ]; then
  HM_PROFILE=$(readlink -f /nix/var/nix/profiles/per-user/root/profile)
fi
if [ -z "$HM_PROFILE" ] || [ ! -d "$HM_PROFILE" ]; then
  echo "[bootstrap] ERROR: could not resolve home-manager profile" >&2
  exit 1
fi
ln -sfT "$HM_PROFILE" /opt/devcell/.local/state/nix/profiles/profile

echo "[bootstrap] home-manager switch complete: $HM_PROFILE"
`, flakePath, hmTarget, archSuffix)
}

// PinGCRootsScript returns a shell script that pins the active nix profile
// as a GC root to prevent garbage collection.
func PinGCRootsScript(stack, modules string) string {
	return fmt.Sprintf(`# Pin GC roots
echo "[bootstrap] pinning GC roots..."
HM_PROFILE=$(readlink -f /opt/devcell/.local/state/nix/profiles/profile 2>/dev/null)
HM_GENERATION=$(readlink -f /opt/devcell/.local/state/nix/profiles/home-manager 2>/dev/null)
HM_PROFILE_HASH=$(basename "$HM_PROFILE" | cut -d- -f1)
mkdir -p /nix/var/nix/gcroots/devcell
ln -sfT "$HM_PROFILE" /nix/var/nix/gcroots/devcell/${HM_PROFILE_HASH}-profile
if [ -n "$HM_GENERATION" ] && [ -d "$HM_GENERATION" ]; then
  ln -sfT "$HM_GENERATION" /nix/var/nix/gcroots/devcell/${HM_PROFILE_HASH}-generation
fi
cat > /nix/var/nix/gcroots/devcell/${HM_PROFILE_HASH}-meta <<METAEOF
stack=%s
modules=%s
profile=$HM_PROFILE
built=$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)
METAEOF
`, stack, modules)
}

// RestoreOwnershipScript returns a shell script that restores file ownership
// to the devcell user after the build steps ran as root.
func RestoreOwnershipScript() string {
	return `# Restore ownership
echo "[bootstrap] restoring ownership..."
mkdir -p /etc/devcell
chown -R 1000:1000 /opt/devcell /etc/devcell 2>/dev/null || true
`
}

// FullBootstrapScript composes all bootstrap steps into a single script.
func FullBootstrapScript(flakePath, stack, modules, hmTarget, archSuffix string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nset -e\n\n")
	b.WriteString(InstallNixScript())
	b.WriteString("\n")
	b.WriteString(CreateDevcellUserScript())
	b.WriteString("\n")
	b.WriteString(WriteNixConfScript())
	b.WriteString("\n")
	b.WriteString(StartNixDaemonScript())
	b.WriteString("\n")
	b.WriteString(InstallHomeManagerScript())
	b.WriteString("\n")
	b.WriteString(InstallDevcellToolsScript())
	b.WriteString("\n")
	b.WriteString(HomeManagerSwitchScript(flakePath, hmTarget, archSuffix))
	b.WriteString("\n")
	b.WriteString(PinGCRootsScript(stack, modules))
	b.WriteString("\n")
	b.WriteString(RestoreOwnershipScript())
	return b.String()
}
